//go:build linux

package main

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

// linuxMeminfo reads MemTotal and MemAvailable from the kernel, in bytes.
func linuxMeminfo() (total, avail int64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		kb, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || kb <= 0 {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			total = kb * 1024
		case "MemAvailable:":
			avail = kb * 1024
		}
	}
	return total, avail
}

// detectTotalRAM returns the installed RAM in bytes, or 0 when it is unknown.
func detectTotalRAM() int64 {
	total, _ := linuxMeminfo()
	return total
}

// detectAvailableRAM returns bytes the kernel can still give to processes.
// MemAvailable already counts reclaimable cache, which is what a large
// photo or music index is allowed to use.
func detectAvailableRAM() int64 {
	_, avail := linuxMeminfo()
	if avail <= 0 {
		return ramFallback()
	}
	return avail
}
