package client

import (
	"net"
	"testing"

	"f2f/internal/protocol"
)

// TestDialPeerEndpointsFallsBackAndAuthenticatesResponder performs a complete
// local handshake after an unused private endpoint fails.
func TestDialPeerAuthenticatesResponder(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	clientID, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	serverID, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	const secret = "secret-fort-123456789"
	cid := protocol.CommunityID("test", secret)
	serverErr := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		sec, _, _, err := AcceptHandshake(conn, serverID)
		if err == nil {
			err = sec.Close()
		}
		serverErr <- err
	}()

	badLn, badErr := net.Listen("tcp", "127.0.0.1:0")
	if badErr != nil {
		t.Fatal(badErr)
	}
	badAddr := badLn.Addr().String()
	_ = badLn.Close()

	sec, err := DialPeerEndpoints([]string{badAddr, ln.Addr().String()}, secret, clientID, cid, serverID.ID)
	if err != nil {
		t.Fatalf("valid handshake rejected: %v", err)
	}
	sec.Close()
	if err := <-serverErr; err != nil {
		t.Fatalf("server handshake failed: %v", err)
	}
}

// TestTuneTCPIgnoresNonTCP checks that a non-TCP connection is left unchanged.
func TestTuneTCPIgnoresNonTCP(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	TuneTCP(left)
}

// TestReadBoundedLineRejectsLongLine checks the handshake memory bound.
func TestReadBoundedLineRejectsLongLine(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	go func() {
		_, _ = right.Write([]byte("123456789"))
	}()
	if _, err := readBoundedLine(left, 8); err == nil {
		t.Fatal("overlong handshake line was accepted")
	}
}
