package files

import "testing"

// TestIndexWorkersLeavesCoresFree checks the CPU reservation on a quiet machine.
func TestIndexWorkersLeavesCoresFree(t *testing.T) {
	prevCPU, prevLoad := indexCPUCount, indexLoadAverage
	t.Cleanup(func() {
		indexCPUCount = prevCPU
		indexLoadAverage = prevLoad
	})
	indexLoadAverage = func() (float64, bool) { return 0, true }

	indexCPUCount = func() int { return 1 }
	if got := IndexWorkers(); got != 1 {
		t.Fatalf("1 cpu: workers = %d", got)
	}
	indexCPUCount = func() int { return 4 }
	if got := IndexWorkers(); got != 3 {
		t.Fatalf("4 cpu: workers = %d", got)
	}
	indexCPUCount = func() int { return 8 }
	if got := IndexWorkers(); got != 6 {
		t.Fatalf("8 cpu: workers = %d", got)
	}
	indexCPUCount = func() int { return 16 }
	if got := IndexWorkers(); got != 14 {
		t.Fatalf("16 cpu: workers = %d", got)
	}
}

// TestIndexWorkersFollowsLoad checks that a busy machine receives fewer hash workers.
func TestIndexWorkersFollowsLoad(t *testing.T) {
	prevCPU, prevLoad := indexCPUCount, indexLoadAverage
	t.Cleanup(func() {
		indexCPUCount = prevCPU
		indexLoadAverage = prevLoad
	})
	indexCPUCount = func() int { return 16 }
	indexLoadAverage = func() (float64, bool) { return 12, true }
	if got := IndexWorkers(); got != 4 {
		t.Fatalf("loaded workers = %d", got)
	}
	indexLoadAverage = func() (float64, bool) { return 20, true }
	if got := IndexWorkers(); got != 1 {
		t.Fatalf("saturated workers = %d", got)
	}
}
