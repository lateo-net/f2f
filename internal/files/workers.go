package files

import (
	"runtime"
	"time"
)

// indexManyCores is the CPU count from which indexing leaves two cores free.
// Smaller machines leave one core free, and a single-core machine still indexes.
const indexManyCores = 8

// indexLoadWait is how long a hash worker pauses while the machine is already busy.
const indexLoadWait = 64 * time.Millisecond

// indexCPUCount and indexLoadAverage are replaced by tests.
var (
	indexCPUCount    = runtime.NumCPU
	indexLoadAverage = readLoadAverage
)

// IndexWorkers returns how many files one index pass may hash at once.
// The count follows the machine: one core stays free, and two cores stay free
// from eight CPUs upward. A loaded machine gets fewer workers, never less than one.
func IndexWorkers() int {
	cpus := indexCPUCount()
	if cpus < 1 {
		cpus = 1
	}
	reserve := 1
	if cpus >= indexManyCores {
		reserve = 2
	}
	workers := cpus - reserve
	if workers < 1 {
		workers = 1
	}
	if load, ok := indexLoadAverage(); ok {
		idle := cpus - int(load)
		if idle < 1 {
			idle = 1
		}
		if workers > idle {
			workers = idle
		}
	}
	if workers < 1 {
		return 1
	}
	return workers
}

// WaitIndexTurn delays the next hash while the one-minute load is above the CPU count.
// Indexing then leaves the busy machine to the other tasks until the load falls.
func WaitIndexTurn(stop func() bool) error {
	return waitIndexTurn(stop)
}

// waitIndexTurn delays the next hash while the one-minute load is above the CPU count.
// Indexing then leaves the busy machine to the other tasks until the load falls.
func waitIndexTurn(stop func() bool) error {
	for indexLoadHigh() {
		if stop != nil && stop() {
			return ErrPaused
		}
		time.Sleep(indexLoadWait)
	}
	if stop != nil && stop() {
		return ErrPaused
	}
	return nil
}

// indexLoadHigh reports whether the host load is already above the CPU count.
// An unreadable load does not stall indexing.
func indexLoadHigh() bool {
	cpus := indexCPUCount()
	if cpus < 1 {
		cpus = 1
	}
	load, ok := indexLoadAverage()
	return ok && load > float64(cpus)
}
