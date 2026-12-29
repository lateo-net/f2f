//go:build linux

package main

import (
	"log"
	"sync"
)

// readAvailableRAM is the free-RAM figure indexBudget consults.
// Tests replace it; the process uses detectAvailableRAM.
var readAvailableRAM = detectAvailableRAM

// readTotalRAM is the installed RAM. Zero means the operating system did not say.
// Tests replace it; the process uses detectTotalRAM.
var readTotalRAM = detectTotalRAM

var ramFallbackOnce sync.Once

// ramFallback is used when the operating system does not answer.
func ramFallback() int64 {
	ramFallbackOnce.Do(func() {
		log.Printf("available RAM unknown, file indexes capped from a 1024 MiB assumption")
	})
	return 1024 << 20
}
