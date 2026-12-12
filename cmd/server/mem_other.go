//go:build !linux && !freebsd && !windows

package main

// detectTotalRAM has no portable source on this OS.
func detectTotalRAM() int64 {
	return 0
}

// detectAvailableRAM has no portable source on this OS.
func detectAvailableRAM() int64 {
	return ramFallback()
}
