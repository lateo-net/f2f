//go:build !linux && !freebsd && !windows

package main

import "errors"

// execServer reports unsupported platforms instead of risking an uncontrolled
// replacement of the running server.
func execServer(args []string) error {
	return errors.New("reload is not supported on this platform")
}
