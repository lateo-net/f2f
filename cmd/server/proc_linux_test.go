//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// TestParseProcStatusReadsRSSAndThreads checks the status fields used by the resource log.
func TestParseProcStatusReadsRSSAndThreads(t *testing.T) {
	rss, threads, ok := parseProcStatus("Name:\tf2f\nVmRSS:\t   2048 kB\nThreads:\t8\n")
	if !ok || rss != 2048 || threads != 8 {
		t.Fatalf("status rss=%d threads=%d ok=%v", rss, threads, ok)
	}
}

// TestParseProcCPUTicksReadsUserAndSystem checks tick parsing when the command name contains spaces.
func TestParseProcCPUTicksReadsUserAndSystem(t *testing.T) {
	// Fields after the command: state, then utime at index 11 and stime at index 12.
	stat := "42 (f2f server) S 1 2 3 4 5 6 7 8 9 10 13 17 0 0 0 0 0 0"
	ticks, ok := parseProcCPUTicks(stat)
	if !ok || ticks != 30 {
		t.Fatalf("ticks %d ok %v", ticks, ok)
	}
}

// TestReadSelfUsageSeesThisProcess checks that the running test process exposes RSS.
func TestReadSelfUsageSeesThisProcess(t *testing.T) {
	usage := readSelfUsage()
	if !usage.OK || usage.RSSKB <= 0 || usage.PID <= 0 {
		t.Fatalf("self usage %+v", usage)
	}
}

// TestReadWrapperPIDFileReadsTheRecordedPid checks the pid file written by the wrapper.
func TestReadWrapperPIDFileReadsTheRecordedPid(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "wrapper.pid"), []byte("4242\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readWrapperPIDFile(dir); got != 4242 {
		t.Fatalf("pid %d", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "wrapper.pid"), []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readWrapperPIDFile(dir); got != 0 {
		t.Fatalf("junk pid %d", got)
	}
}

// TestWrapperPIDIgnoresAPidThatIsNotTheFront checks that a stale pid file is not sampled.
func TestWrapperPIDIgnoresAPidThatIsNotTheFront(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "wrapper.pid"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := wrapperPID(dir); got != 0 {
		t.Fatalf("wrapper pid %d", got)
	}
	count, _, _, ok := readWrapperUsage(dir)
	if !ok || count != 0 {
		t.Fatalf("usage count=%d ok=%v", count, ok)
	}
}
