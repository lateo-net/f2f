//go:build linux

package main

import (
	"sync"
	"time"
)

// readLoad is the 1-minute load average and the number of CPUs.
// ok is false when the operating system does not report a load average.
// Tests replace it; the process uses detectLoad.
var readLoad = detectLoad

// readDisk is the free and total space of the volume that holds path.
// ok is false when the operating system does not say.
// Tests replace it; the process uses detectDisk.
var readDisk = detectDisk

// readLoadDetail is the 1, 5, and 15 minute load averages and the CPU count.
// ok is false when the operating system does not report them.
// Tests replace it; the process uses detectLoadDetail.
var readLoadDetail = detectLoadDetail

// readUptime is how long the machine has been up.
// ok is false when the operating system does not say.
// Tests replace it; the process uses detectUptime.
var readUptime = detectUptime

// readCPUTemps is one line per exposed temperature sensor. The historical
// name is kept for tests and existing callers; non-CPU sensors are included.
// An empty slice means the system did not provide one.
// Tests replace it; the process uses detectCPUTemps.
var readCPUTemps = detectCPUTemps

// readCPUUsage returns the host CPU busy percentage over a short sampling interval.
// A failed kernel read returns ok=false.
var readCPUUsage = detectCPUUsage

var resourceStatusCache struct {
	mu      sync.Mutex
	value   string
	updated time.Time
}
