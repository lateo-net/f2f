//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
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

const maxDetectedTemperatures = 32

// detectCPUTemps lists temperatures exposed by the kernel. The historical name
// is kept for the existing injection point, but non-CPU sensors are included.
func detectCPUTemps() []string {
	return detectTemperatures("/sys/class/hwmon", "/sys/class/thermal")
}

// detectTemperatures reads hwmon chips and thermal zones from the supplied roots.
// It accepts every valid sensor; cpuSensor is used only to keep non-CPU readings
// visible when a machine exposes more sensors than the display limit.
func detectTemperatures(hwmonRoot, thermalRoot string) []string {
	type reading struct {
		line string
		cpu  bool
	}
	var readings []reading
	seen := make(map[string]bool)
	add := func(title, raw string, cpu bool) {
		celsius, ok := milliCelsius(raw)
		if !ok {
			return
		}
		title = strings.Join(strings.Fields(title), " ")
		if title == "" {
			title = "capteur"
		}
		key := title + "\x00" + fmt.Sprintf("%.3f", celsius)
		if seen[key] {
			return
		}
		seen[key] = true
		readings = append(readings, reading{line: fmt.Sprintf("%s : %.0f °C", title, celsius), cpu: cpu})
	}

	entries, err := os.ReadDir(hwmonRoot)
	if err == nil {
		for _, entry := range entries {
			base := filepath.Join(hwmonRoot, entry.Name())
			chip := readSysLine(filepath.Join(base, "name"))
			inputs, err := filepath.Glob(filepath.Join(base, "temp*_input"))
			if err != nil {
				continue
			}
			for _, input := range inputs {
				name := filepath.Base(input)
				suffix := strings.TrimSuffix(strings.TrimPrefix(name, "temp"), "_input")
				if _, err := strconv.Atoi(suffix); err != nil {
					continue
				}
				label := readSysLine(filepath.Join(base, "temp"+suffix+"_label"))
				title := label
				if title == "" {
					title = chip
				}
				if title == "" {
					title = entry.Name()
				}
				if chip != "" && label != "" && chip != label {
					title = chip + " — " + label
				}
				add(title, readSysLine(input), cpuSensor(chip, label))
			}
		}
	}

	zones, err := os.ReadDir(thermalRoot)
	if err == nil {
		for _, entry := range zones {
			if !strings.HasPrefix(entry.Name(), "thermal_zone") {
				continue
			}
			base := filepath.Join(thermalRoot, entry.Name())
			kind := readSysLine(filepath.Join(base, "type"))
			if kind == "" {
				kind = entry.Name()
			}
			add(kind, readSysLine(filepath.Join(base, "temp")), cpuSensor(kind, ""))
		}
	}

	// Non-CPU sensors come first only when the output has to be truncated.
	sort.SliceStable(readings, func(i, j int) bool {
		return !readings[i].cpu && readings[j].cpu
	})
	if len(readings) > maxDetectedTemperatures {
		readings = readings[:maxDetectedTemperatures]
	}
	lines := make([]string, 0, len(readings))
	for _, reading := range readings {
		lines = append(lines, reading.line)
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
