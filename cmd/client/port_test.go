package main

import "testing"

// TestListenRejectsLowConfiguredPort checks that a client cannot bind a port
// below the client port minimum, even when the operating system would allow it.
func TestListenRejectsLowConfiguredPort(t *testing.T) {
	c := &Client{}
	for _, addr := range []string{"127.0.0.1:80", "127.0.0.1:1024"} {
		if err := c.listenAndSwapLocked(addr); err == nil {
			t.Fatalf("low port %q was accepted", addr)
		}
	}
}
