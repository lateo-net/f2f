//go:build linux || freebsd

package main

import (
	"os"
	"syscall"
)

// execServer replaces the admin CLI process with a fresh server process. This
// avoids leaving a detached child behind after a graceful reload.
func execServer(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	argv := append([]string{exe}, args...)
	return syscall.Exec(exe, argv, os.Environ())
}
