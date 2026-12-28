//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeSensorFile creates one fake sysfs value for the detector test.
func writeSensorFile(t *testing.T, path, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestDetectTemperaturesIncludesNonCPUSensors checks that hwmon and thermal
// readings are both collected, including sensors beyond the first eight inputs.
func TestDetectTemperaturesIncludesNonCPUSensors(t *testing.T) {
	root := t.TempDir()
	hwmon := filepath.Join(root, "hwmon")
	thermal := filepath.Join(root, "thermal")
	writeSensorFile(t, filepath.Join(hwmon, "hwmon0", "name"), "k10temp")
	writeSensorFile(t, filepath.Join(hwmon, "hwmon0", "temp1_input"), "49000")
	writeSensorFile(t, filepath.Join(hwmon, "hwmon0", "temp1_label"), "Tctl")
	writeSensorFile(t, filepath.Join(hwmon, "hwmon1", "name"), "nvidia")
	writeSensorFile(t, filepath.Join(hwmon, "hwmon1", "temp1_input"), "61000")
	writeSensorFile(t, filepath.Join(hwmon, "hwmon1", "temp1_label"), "GPU")
	writeSensorFile(t, filepath.Join(hwmon, "hwmon1", "temp9_input"), "62000")
	writeSensorFile(t, filepath.Join(hwmon, "hwmon1", "temp9_label"), "GPU edge")
	writeSensorFile(t, filepath.Join(thermal, "thermal_zone0", "type"), "acpi")
	writeSensorFile(t, filepath.Join(thermal, "thermal_zone0", "temp"), "55000")
	writeSensorFile(t, filepath.Join(thermal, "thermal_zone1", "type"), "x86_pkg_temp")
	writeSensorFile(t, filepath.Join(thermal, "thermal_zone1", "temp"), "50000")

	got := strings.Join(detectTemperatures(hwmon, thermal), "\n")
	for _, want := range []string{"Tctl", "49 °C", "nvidia — GPU", "61 °C", "GPU edge", "62 °C", "acpi", "55 °C", "x86_pkg_temp", "50 °C"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
}
