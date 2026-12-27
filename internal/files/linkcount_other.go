//go:build !linux && !freebsd && !darwin && !windows

package files

import "os"

// hasMultipleLinks is a fallback for platforms whose FileInfo does not expose
// a portable link count. Supported Windows builds use the descriptor check in
// linkcount_windows.go; other targets retain the no-follow and identity checks.
func hasMultipleLinks(os.FileInfo) bool {
	return false
}

// fileHasMultipleLinks is the descriptor-based counterpart used by secure
// file opens. Unsupported platforms fail closed rather than claiming to have
// verified a link count.
func fileHasMultipleLinks(_ *os.File, _ os.FileInfo) bool {
	return true
}
