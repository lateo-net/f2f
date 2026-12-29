//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// procUsage is one process reading used by the resource log and the metrics table.
type procUsage struct {
	PID      int
	RSSKB    int64
	CPUTicks int64
	Threads  int
	OK       bool
}

// readSelfUsage reads RSS, CPU ticks, and thread count for this process.
func readSelfUsage() procUsage {
	return readProcUsage(os.Getpid())
}

// readWrapperUsage reads the WSGI front named by wrapper.pid, or the parent
// process when that parent is the front. It does not walk /proc: on shared
// hosting a full scan is unnecessary, and the front is already known.
// A dedicated server without that front returns count 0 and ok true.
func readWrapperUsage(dataDir string) (count int, rssKB, cpuTicks int64, ok bool) {
	pid := wrapperPID(dataDir)
	if pid <= 0 {
		return 0, 0, 0, true
	}
	usage := readProcUsage(pid)
	if !usage.OK {
		return 0, 0, 0, true
	}
	return 1, usage.RSSKB, usage.CPUTicks, true
}

// wrapperPID returns the WSGI process to sample, or 0 when none is identified.
// wrapper.pid wins, because a server started by cron is reparented after that
// short Python process exits. The parent pid covers a server started by
// Passenger before the pid file exists.
func wrapperPID(dataDir string) int {
	uid := os.Getuid()
	if pid := readWrapperPIDFile(dataDir); pid > 1 && wrapperProcess(pid, uid, dataDir) {
		return pid
	}
	parent := os.Getppid()
	if parent > 1 && wrapperProcess(parent, uid, dataDir) {
		return parent
	}
	return 0
}

// readWrapperPIDFile reads the pid written by the WSGI wrapper.
// A missing or unreadable file returns 0.
func readWrapperPIDFile(dataDir string) int {
	if dataDir == "" {
		return 0
	}
	body, err := os.ReadFile(filepath.Join(dataDir, "wrapper.pid"))
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(body)))
	if err != nil || pid <= 1 {
		return 0
	}
	return pid
}

// wrapperProcess reports a same-account WSGI front. Command lines stay unread
// by callers: only the match result is kept.
func wrapperProcess(pid, uid int, dataDir string) bool {
	status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return false
	}
	if procUID(string(status)) != uid {
		return false
	}
	cmdline, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	text := strings.ReplaceAll(string(cmdline), "\x00", " ")
	if strings.Contains(text, "wrapper_wsgi") || strings.Contains(text, "passenger_wsgi") {
		return true
	}
	if dataDir == "" || !pythonProcess(pid, text) {
		return false
	}
	cwd, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/cwd")
	if err != nil {
		return false
	}
	return filepath.Clean(cwd) == filepath.Clean(dataDir)
}

// pythonProcess reports a Python interpreter from its command line or executable.
func pythonProcess(pid int, cmdline string) bool {
	fields := strings.Fields(cmdline)
	if len(fields) > 0 && strings.Contains(strings.ToLower(filepath.Base(fields[0])), "python") {
		return true
	}
	exe, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(filepath.Base(exe)), "python")
}

// readProcUsage reads one pid. A missing or unreadable process returns OK false.
func readProcUsage(pid int) procUsage {
	usage := procUsage{PID: pid, RSSKB: -1, CPUTicks: -1, Threads: -1}
	status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return usage
	}
	rss, threads, statusOK := parseProcStatus(string(status))
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return usage
	}
	ticks, statOK := parseProcCPUTicks(string(stat))
	if !statusOK || !statOK {
		return usage
	}
	usage.RSSKB = rss
	usage.Threads = threads
	usage.CPUTicks = ticks
	usage.OK = true
	return usage
}

// parseProcStatus reads VmRSS and Threads from /proc/<pid>/status.
func parseProcStatus(text string) (rssKB int64, threads int, ok bool) {
	rssKB, threads = -1, -1
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "VmRSS:":
			n, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil || n < 0 {
				return -1, -1, false
			}
			rssKB = n
		case "Threads:":
			n, err := strconv.Atoi(fields[1])
			if err != nil || n < 0 {
				return -1, -1, false
			}
			threads = n
		}
	}
	return rssKB, threads, rssKB >= 0 && threads >= 0
}

// parseProcCPUTicks reads utime+stime from /proc/<pid>/stat.
// The command name is wrapped in parentheses and may contain spaces.
func parseProcCPUTicks(text string) (int64, bool) {
	end := strings.LastIndex(text, ")")
	if end < 0 || end+2 >= len(text) {
		return 0, false
	}
	fields := strings.Fields(text[end+2:])
	// After the command, field 0 is state. utime is field 11, stime field 12.
	if len(fields) < 13 {
		return 0, false
	}
	utime, err1 := strconv.ParseInt(fields[11], 10, 64)
	stime, err2 := strconv.ParseInt(fields[12], 10, 64)
	if err1 != nil || err2 != nil || utime < 0 || stime < 0 {
		return 0, false
	}
	return utime + stime, true
}

// procUID reads the real uid from a status file. A missing uid returns -1.
func procUID(status string) int {
	for _, line := range strings.Split(status, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "Uid:" {
			n, err := strconv.Atoi(fields[1])
			if err != nil {
				return -1
			}
			return n
		}
	}
	return -1
}

// clockTicks is USER_HZ on Linux. It turns CPU ticks into seconds.
func clockTicks() int64 {
	return 100
}
