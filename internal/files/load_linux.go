//go:build linux

package files

import (
	"os"
	"strconv"
	"strings"
)

// readLoadAverage returns the Linux 1-minute load average.
// A missing or malformed /proc/loadavg leaves indexing on the CPU reservation alone.
func readLoadAverage() (float64, bool) {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0, false
	}
	load, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || load < 0 {
		return 0, false
	}
	return load, true
}
