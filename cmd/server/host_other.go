//go:build !linux

package main

// detectLoad has no portable source on this OS.
func detectLoad() (float64, int, bool) {
	return 0, 0, false
}

// detectDisk has no portable source on this OS.
func detectDisk(string) (int64, int64, bool) {
	return 0, 0, false
}
