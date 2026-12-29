//go:build linux

package main

import (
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
