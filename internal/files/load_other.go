//go:build !linux

package files

// readLoadAverage reports that this platform does not expose a load average
// used by indexing. The worker count then follows the CPU reservation only.
func readLoadAverage() (float64, bool) {
	return 0, false
}
