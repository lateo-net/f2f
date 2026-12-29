//go:build linux

package main

import (
	"os"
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

// clockTicks is USER_HZ on Linux. It turns CPU ticks into seconds.
func clockTicks() int64 {
	return 100
}
