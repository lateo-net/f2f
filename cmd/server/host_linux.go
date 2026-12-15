//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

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

// detectCPUUsage samples /proc/stat twice to estimate busy CPU time across the host.
func detectCPUUsage() (int, bool) {
	firstTotal, firstIdle, ok := readCPUTicks()
	if !ok {
		return 0, false
	}
	time.Sleep(200 * time.Millisecond)
	lastTotal, lastIdle, ok := readCPUTicks()
	if !ok || lastTotal <= firstTotal {
		return 0, false
	}
	total := lastTotal - firstTotal
	idle := lastIdle - firstIdle
	if idle < 0 {
		return 0, false
	}
	used := total - idle
	if used < 0 {
		used = 0
	}
	if used > total {
		used = total
	}
	return int((used*100 + total/2) / total), true
}

// readCPUTicks reads aggregate CPU ticks, including idle and iowait time.
func readCPUTicks() (total, idle int64, ok bool) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	for _, line := range strings.SplitN(string(b), "\n", 2) {
		fields := strings.Fields(line)
		if len(fields) < 5 || fields[0] != "cpu" {
			return 0, 0, false
		}
		var ticks []int64
		for _, field := range fields[1:] {
			value, err := strconv.ParseInt(field, 10, 64)
			if err != nil || value < 0 {
				return 0, 0, false
			}
			ticks = append(ticks, value)
		}
		// Guest counters are already included in user/nice; count only the first eight fields.
		for i, value := range ticks {
			if i < 8 {
				total += value
			}
		}
		idle = ticks[3]
		if len(ticks) > 4 {
			idle += ticks[4]
		}
		return total, idle, total > 0
	}
	return 0, 0, false
}

// detectLoadDetail reads the three load averages from the kernel.
func detectLoadDetail() (float64, float64, float64, int, bool) {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0, 0, 0, 0, false
	}
	fields := strings.Fields(string(b))
	if len(fields) < 3 {
		return 0, 0, 0, 0, false
	}
	one, err1 := strconv.ParseFloat(fields[0], 64)
	five, err5 := strconv.ParseFloat(fields[1], 64)
	fifteen, err15 := strconv.ParseFloat(fields[2], 64)
	cpus := runtime.NumCPU()
	if err1 != nil || err5 != nil || err15 != nil || cpus < 1 {
		return 0, 0, 0, 0, false
	}
	return one, five, fifteen, cpus, true
}

// detectUptime reads how long the kernel has been running.
func detectUptime() (time.Duration, bool) {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0, false
	}
	sec, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || sec < 0 {
		return 0, false
	}
	return time.Duration(sec * float64(time.Second)), true
}

// detectCPUTemps lists processor temperatures the kernel exposes.
// Other sensors, such as a disk or a wireless card, are left out.
func detectCPUTemps() []string {
	var lines []string
	entries, err := os.ReadDir("/sys/class/hwmon")
	if err == nil {
		for _, e := range entries {
			base := filepath.Join("/sys/class/hwmon", e.Name())
			chip := readSysLine(filepath.Join(base, "name"))
			for i := 1; i <= 8; i++ {
				raw := readSysLine(filepath.Join(base, fmt.Sprintf("temp%d_input", i)))
				if raw == "" {
					continue
				}
				label := readSysLine(filepath.Join(base, fmt.Sprintf("temp%d_label", i)))
				if !cpuSensor(chip, label) {
					continue
				}
				celsius, ok := milliCelsius(raw)
				if !ok {
					continue
				}
				title := label
				if title == "" {
					title = chip
				}
				if title == "" {
					title = "processeur"
				}
				lines = append(lines, fmt.Sprintf("%s : %.0f °C", title, celsius))
			}
		}
	}
	if len(lines) == 0 {
		zones, err := os.ReadDir("/sys/class/thermal")
		if err == nil {
			for _, e := range zones {
				if !strings.HasPrefix(e.Name(), "thermal_zone") {
					continue
				}
				base := filepath.Join("/sys/class/thermal", e.Name())
				kind := readSysLine(filepath.Join(base, "type"))
				if !cpuSensor(kind, "") {
					continue
				}
				celsius, ok := milliCelsius(readSysLine(filepath.Join(base, "temp")))
				if !ok {
					continue
				}
				lines = append(lines, fmt.Sprintf("%s : %.0f °C", kind, celsius))
			}
		}
	}
	if len(lines) > 12 {
		lines = lines[:12]
	}
	return lines
}

// cpuSensor reports a chip or label that belongs to the processor.
func cpuSensor(chip, label string) bool {
	s := strings.ToLower(chip + " " + label)
	for _, k := range []string{"k10temp", "coretemp", "zenpower", "cpu", "core", "tctl", "tdie", "tccd", "package", "pkg"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// milliCelsius converts a sysfs millidegree value. Values outside 0–150 °C are ignored.
func milliCelsius(raw string) (float64, bool) {
	n, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil {
		return 0, false
	}
	c := n / 1000
	if c < 0 || c > 150 {
		return 0, false
	}
	return c, true
}

// readSysLine reads one short sysfs value. A missing file is an empty string.
func readSysLine(path string) string {
	b, err := os.ReadFile(path)
	if err != nil || len(b) > 128 {
		return ""
	}
	return strings.TrimSpace(string(b))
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
