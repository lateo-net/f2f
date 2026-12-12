//go:build linux

package main

import (
	"os"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// detectLoad reads the 1-minute load average from the kernel.
func detectLoad() (float64, int, bool) {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0, 0, false
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0, 0, false
	}
	load, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, 0, false
	}
	cpus := runtime.NumCPU()
	if cpus < 1 {
		return 0, 0, false
	}
	return load, cpus, true
}

// detectDisk reads the free and total bytes of the volume that holds path.
// Free space is what a normal process can still use, not the root reserve.
func detectDisk(path string) (int64, int64, bool) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil || st.Blocks == 0 || st.Bsize <= 0 {
		return 0, 0, false
	}
	total := int64(st.Blocks) * int64(st.Bsize)
	free := int64(st.Bavail) * int64(st.Bsize)
	if total <= 0 {
		return 0, 0, false
	}
	if free < 0 {
		free = 0
	}
	return free, total, true
}
