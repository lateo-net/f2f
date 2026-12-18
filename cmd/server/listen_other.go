//go:build !unix

package main

import (
	"fmt"
	"net"
	"strings"
)

// listenAddr opens a TCP listen address. Unix sockets are the shared-hosting
// backend and are not available on this platform.
func listenAddr(addr string) (net.Listener, error) {
	if strings.HasPrefix(addr, "unix:") {
		return nil, fmt.Errorf("unix sockets are not supported on this platform")
	}
	return net.Listen("tcp", addr)
}
