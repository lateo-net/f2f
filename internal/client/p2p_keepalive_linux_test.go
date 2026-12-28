//go:build linux

package client

import (
	"net"
	"testing"

	"golang.org/x/sys/unix"
)

// TestTuneTCPEnablesKeepAlive checks that a peer socket probes a quiet link
// with the short idle, interval, and count instead of the kernel defaults.
func TestTuneTCPEnablesKeepAlive(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			accepted <- nil
			return
		}
		accepted <- conn
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	peer := <-accepted
	if peer == nil {
		t.Fatal("local accept failed")
	}
	defer peer.Close()

	TuneTCP(conn)
	tc, ok := conn.(*net.TCPConn)
	if !ok {
		t.Fatal("dialed connection is not TCP")
	}
	raw, err := tc.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var idle, interval, count, on int
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		on, sockErr = unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_KEEPALIVE)
		if sockErr != nil {
			return
		}
		idle, sockErr = unix.GetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_KEEPIDLE)
		if sockErr != nil {
			return
		}
		interval, sockErr = unix.GetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_KEEPINTVL)
		if sockErr != nil {
			return
		}
		count, sockErr = unix.GetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_KEEPCNT)
	}); err != nil {
		t.Fatal(err)
	}
	if sockErr != nil {
		t.Fatal(sockErr)
	}
	if on == 0 {
		t.Fatal("keepalive was left disabled")
	}
	if idle != int(tcpKeepAliveIdle.Seconds()) {
		t.Fatalf("keepalive idle = %d, want %d", idle, int(tcpKeepAliveIdle.Seconds()))
	}
	if interval != int(tcpKeepAliveInterval.Seconds()) {
		t.Fatalf("keepalive interval = %d, want %d", interval, int(tcpKeepAliveInterval.Seconds()))
	}
	if count != tcpKeepAliveCount {
		t.Fatalf("keepalive count = %d, want %d", count, tcpKeepAliveCount)
	}
}
