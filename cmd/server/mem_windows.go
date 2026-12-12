//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

// memoryStatusEx matches the Windows MEMORYSTATUSEX layout.
type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

var globalMemoryStatusEx = syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

// windowsMemory reads the physical RAM figures. ok is false when the call fails.
func windowsMemory() (total, avail int64, ok bool) {
	var m memoryStatusEx
	m.Length = uint32(unsafe.Sizeof(m))
	r, _, _ := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m)))
	if r == 0 {
		return 0, 0, false
	}
	return int64(m.TotalPhys), int64(m.AvailPhys), true
}

// detectTotalRAM returns the installed RAM in bytes, or 0 when it is unknown.
func detectTotalRAM() int64 {
	total, _, ok := windowsMemory()
	if !ok {
		return 0
	}
	return total
}

// detectAvailableRAM returns the physical bytes Windows still offers to processes.
func detectAvailableRAM() int64 {
	_, avail, ok := windowsMemory()
	if !ok || avail <= 0 {
		return ramFallback()
	}
	return avail
}
