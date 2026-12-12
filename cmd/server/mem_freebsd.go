//go:build freebsd

package main

import "golang.org/x/sys/unix"

// detectTotalRAM returns the physical RAM in bytes, or 0 when it is unknown.
func detectTotalRAM() int64 {
	n, err := unix.SysctlUint64("hw.physmem")
	if err != nil || n == 0 {
		return 0
	}
	return int64(n)
}

// detectAvailableRAM returns bytes that are free, inactive, or cached.
// Those pages are what the system can give to a large file index.
func detectAvailableRAM() int64 {
	page, err := unix.SysctlUint64("hw.pagesize")
	if err != nil || page == 0 {
		return ramFallback()
	}
	var pages uint64
	for _, name := range []string{
		"vm.stats.vm.v_free_count",
		"vm.stats.vm.v_inactive_count",
		"vm.stats.vm.v_cache_count",
	} {
		n, err := unix.SysctlUint64(name)
		if err != nil {
			continue
		}
		pages += n
	}
	if pages == 0 {
		return ramFallback()
	}
	return int64(pages * page)
}
