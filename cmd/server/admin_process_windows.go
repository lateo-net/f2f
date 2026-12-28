//go:build windows

package main

import (
	"os"
	"os/exec"
)

// execServer starts the replacement server and releases the admin CLI process.
// The old server has already closed its stores and removed the control file.
func execServer(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = os.Environ()
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
