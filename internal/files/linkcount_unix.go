//go:build linux || freebsd || darwin

package files

import (
	"os"
	"syscall"
)

// hasMultipleLinks reports whether a regular file has more than one directory
// entry. The no-follow identity checks alone cannot distinguish a hard link
// inside a share from the authorized file itself.
func hasMultipleLinks(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Nlink > 1
}

// fileHasMultipleLinks checks the opened descriptor as well as its metadata.
// On Unix the descriptor and FileInfo describe the same inode, so this keeps
// the check available at every point where a file is opened.
func fileHasMultipleLinks(_ *os.File, info os.FileInfo) bool {
	return hasMultipleLinks(info)
}
