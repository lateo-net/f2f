//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// kernelGPUStatus returns normalized kernel GPU information, or an empty string
// when the kernel exposes nothing usable.
func kernelGPUStatus() string {
	return formatGPUReadings(kernelGPUReadings())
}

// kernelGPUReadings reads DRM, PCI and NVIDIA kernel information. Device paths,
// serial numbers and process command lines are deliberately not returned.
func kernelGPUReadings() []gpuReading {
	var rows []gpuReading
	seen := make(map[string]bool)
	add := func(row gpuReading, key string) {
		if key == "" {
			key = row.Source + "|" + row.Name + "|" + row.Detail
		}
		if seen[key] {
			return
		}
		seen[key] = true
		rows = append(rows, row)
	}

	if entries, err := os.ReadDir("/sys/class/drm"); err == nil {
		for _, entry := range entries {
			if !isDRMGpuCard(entry.Name()) {
				continue
			}
			base := filepath.Join("/sys/class/drm", entry.Name())
			device := filepath.Join(base, "device")
			vendor := readGPUKernelFile(filepath.Join(device, "vendor"))
			deviceID := readGPUKernelFile(filepath.Join(device, "device"))
			driver := gpuKernelDriver(device)
			uevent := readGPUKernelFile(filepath.Join(device, "uevent"))
			if driver == "" {
				driver = gpuKernelValue(uevent, "DRIVER")
			}
			pciID := gpuKernelValue(uevent, "PCI_ID")
			if pciID == "" {
				pciID = gpuKernelPCIID(vendor, deviceID)
			}
			slot := gpuKernelValue(uevent, "PCI_SLOT_NAME")
			status := readGPUKernelFile(filepath.Join(base, "status"))
			detail := gpuKernelDetail(
				gpuKernelOptional("PCI", pciID),
				gpuKernelOptional("slot", slot),
				gpuKernelOptional("driver", driver),
				status,
			)
			key := vendor + "|" + deviceID + "|" + driver
			if key == "||" {
				key = entry.Name()
			}
			add(gpuReading{Source: "kernel", Name: gpuKernelVendorName(vendor), Detail: detail}, key)
		}
	}

	if entries, err := os.ReadDir("/sys/bus/pci/devices"); err == nil {
		for _, entry := range entries {
			base := filepath.Join("/sys/bus/pci/devices", entry.Name())
			class := readGPUKernelFile(filepath.Join(base, "class"))
			driver := gpuKernelDriver(base)
			if class != "0x030000" && class != "0x030200" && !gpuKernelDriverIsGPU(driver) {
				continue
			}
			vendor := readGPUKernelFile(filepath.Join(base, "vendor"))
			deviceID := readGPUKernelFile(filepath.Join(base, "device"))
			pciID := gpuKernelPCIID(vendor, deviceID)
			detail := gpuKernelDetail(
				gpuKernelOptional("PCI", pciID),
				gpuKernelOptional("driver", driver),
			)
			key := vendor + "|" + deviceID + "|" + driver
			if key == "||" {
				key = entry.Name()
			}
			add(gpuReading{Source: "kernel", Name: gpuKernelVendorName(vendor), Detail: detail}, key)
		}
	}

	for _, row := range kernelNVIDIAReadings() {
		add(row, "nvidia|"+row.Name+"|"+row.Detail)
	}
	return rows
}

// isDRMGpuCard reports whether name is exactly card followed by digits.
func isDRMGpuCard(name string) bool {
	if !strings.HasPrefix(name, "card") || len(name) <= len("card") {
		return false
	}
	for _, r := range name[len("card"):] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// readGPUKernelFile reads one bounded kernel text file.
func readGPUKernelFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil || len(b) > 4096 {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// gpuKernelDriver returns only the basename of a kernel driver symlink.
func gpuKernelDriver(path string) string {
	link, err := os.Readlink(filepath.Join(path, "driver"))
	if err != nil {
		return ""
	}
	return filepath.Base(link)
}

// gpuKernelValue reads a key/value line using either '=' or ':'.
func gpuKernelValue(content, key string) string {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		for _, separator := range []string{"=", ":"} {
			k, value, ok := strings.Cut(line, separator)
			if ok && strings.EqualFold(strings.TrimSpace(k), key) {
				return strings.TrimSpace(value)
			}
		}
	}
	return ""
}

// gpuKernelPCIID normalizes a PCI vendor/device pair.
func gpuKernelPCIID(vendor, device string) string {
	vendor = strings.TrimPrefix(strings.TrimSpace(vendor), "0x")
	device = strings.TrimPrefix(strings.TrimSpace(device), "0x")
	if vendor == "" || device == "" {
		return ""
	}
	return vendor + ":" + device
}

// gpuKernelVendorName maps common PCI vendors to readable names.
func gpuKernelVendorName(vendor string) string {
	vendor = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(vendor), "0x"))
	switch vendor {
	case "10de":
		return "NVIDIA"
	case "1002":
		return "AMD"
	case "8086":
		return "Intel"
	default:
		return "GPU"
	}
}

// gpuKernelDriverIsGPU reports whether a driver name belongs to a GPU driver.
func gpuKernelDriverIsGPU(driver string) bool {
	driver = strings.ToLower(driver)
	for _, name := range []string{"nvidia", "amdgpu", "radeon", "i915", "xe", "nouveau"} {
		if strings.Contains(driver, name) {
			return true
		}
	}
	return false
}

// gpuKernelOptional formats a labeled detail only when value is non-empty.
func gpuKernelOptional(label, value string) string {
	if strings.TrimSpace(value) == "" {
		return ""
	}
	return label + " " + strings.TrimSpace(value)
}

// gpuKernelDetail joins non-empty detail fields without exposing file paths.
func gpuKernelDetail(parts ...string) string {
	var kept []string
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, ", ")
}

// kernelNVIDIAReadings reads NVIDIA's kernel information when available.
func kernelNVIDIAReadings() []gpuReading {
	var rows []gpuReading
	entries, err := os.ReadDir("/proc/driver/nvidia/gpus")
	if err != nil {
		return nil
	}
	for _, entry := range entries {
		if len(rows) >= maxGPURows {
			break
		}
		base := filepath.Join("/proc/driver/nvidia/gpus", entry.Name())
		information := readGPUKernelFile(filepath.Join(base, "information"))
		name := gpuKernelValue(information, "Model")
		if name == "" {
			name = "NVIDIA GPU " + entry.Name()
		}
		pci := gpuKernelValue(information, "PCI")
		if pci == "" {
			pci = gpuKernelValue(information, "Bus")
		}
		temperature := gpuKernelLastNumber(readGPUKernelFile(filepath.Join(base, "temperature")))
		detail := gpuKernelDetail(
			gpuKernelOptional("PCI", pci),
			"driver nvidia",
		)
		rows = append(rows, gpuReading{
			Source:      "kernel",
			Name:        name,
			Temperature: gpuWithUnit(temperature, "°C"),
			Detail:      detail,
		})
	}
	return rows
}

// gpuKernelLastNumber extracts a numeric value from a small kernel text file.
func gpuKernelLastNumber(text string) string {
	fields := strings.Fields(text)
	for i := len(fields) - 1; i >= 0; i-- {
		token := strings.Trim(fields[i], ",:()[]{}%")
		if _, err := strconv.ParseFloat(token, 64); err == nil {
			return token
		}
	}
	return ""
}
