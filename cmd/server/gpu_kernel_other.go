//go:build !linux

package main

// kernelGPUStatus has no portable kernel GPU source on this OS.
func kernelGPUStatus() string {
	return ""
}
