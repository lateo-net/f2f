//go:build !linux

package main

import "time"

// detectLoad has no portable source on this OS.
func detectLoad() (float64, int, bool) {
	return 0, 0, false
}

// detectDisk has no portable source on this OS.
func detectDisk(string) (int64, int64, bool) {
	return 0, 0, false
}

// detectLoadDetail has no portable source on this OS.
func detectLoadDetail() (float64, float64, float64, int, bool) {
	return 0, 0, 0, 0, false
}

// detectUptime has no portable source on this OS.
func detectUptime() (time.Duration, bool) {
	return 0, false
}

// detectCPUTemps has no portable temperature source on this OS.
func detectCPUTemps() []string {
	return nil
}

// detectCPUUsage has no portable host CPU source on this OS.
func detectCPUUsage() (int, bool) {
	return 0, false
}
