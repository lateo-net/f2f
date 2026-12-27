//go:build windows

package files

import (
	"os"

	"golang.org/x/sys/windows"
)

// hasMultipleLinks is only a fallback for Lstat-only metadata on Windows,
// where FileInfo does not expose a link count. Security-sensitive opens use
// fileHasMultipleLinks with the opened descriptor instead.
func hasMultipleLinks(os.FileInfo) bool {
	return false
}

// fileHasMultipleLinks asks Windows for the opened file's directory-entry
// count. A failed query is treated as unsafe; it must never turn into permission
// to write through a hard link.
func fileHasMultipleLinks(file *os.File, _ os.FileInfo) bool {
	if file == nil {
		return true
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info); err != nil {
		return true
	}
	return info.NumberOfLinks > 1
}
