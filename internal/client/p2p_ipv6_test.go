package client

import (
	"net"
	"testing"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/session"
)

// TestDialPeerEndpointsIPv6ExchangesFrames verifies that an IPv6 peer can
// complete the handshake and exchange encrypted frames in both directions.
func TestDialPeerEndpointsIPv6ExchangesFrames(t *testing.T) {
	ln, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	defer ln.Close()

	clientID, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	remoteID, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	const secret = "secret-ipv6-123456789"
	cid := protocol.CommunityID("ipv6-test", secret)

	serverErr := make(chan error, 1)
	serverDone := make(chan struct{}, 1)
	receivedCh := make(chan []byte, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		if _, _, _, err := HandleHandshake(conn, remoteID); err != nil {
			serverErr <- err
			return
		}
		localNonce, remoteNonce, err := session.ExchangeNonces(conn)
		if err != nil {
			serverErr <- err
			return
		}
		sendKey, recvKey := session.DeriveSessionKeys(secret, localNonce, remoteNonce, false)
		sec, err := session.NewSecureConn(conn, sendKey, recvKey)
		if err != nil {
			serverErr <- err
			return
		}
		defer sec.Close()
		msg, err := sec.ReadMessage()
		if err != nil {
			serverErr <- err
			return
		}
		receivedCh <- msg
		if err := sec.WriteMessage([]byte("CHAT from ipv6 peer")); err != nil {
			serverErr <- err
			return
		}
		serverDone <- struct{}{}
	}()

	sec, err := DialPeerEndpoints([]string{ln.Addr().String()}, secret, clientID, cid, remoteID.ID)
	if err != nil {
		t.Fatalf("IPv6 dial failed: %v", err)
	}
	defer sec.Close()
	if err := sec.WriteMessage([]byte("CHAT from ipv6 client")); err != nil {
		t.Fatalf("IPv6 client write failed: %v", err)
	}

	type frameResult struct {
		frame []byte
		err   error
	}
	readCh := make(chan frameResult, 1)
	go func() {
		frame, err := sec.ReadMessage()
		readCh <- frameResult{frame: frame, err: err}
	}()

	select {
	case got := <-receivedCh:
		if string(got) != "CHAT from ipv6 client" {
			t.Fatalf("peer received %q", got)
		}
	case err := <-serverErr:
		t.Fatalf("IPv6 peer failed while reading: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("IPv6 peer did not receive the client frame")
	}

	select {
	case result := <-readCh:
		if result.err != nil {
			t.Fatalf("IPv6 client read failed: %v", result.err)
		}
		if string(result.frame) != "CHAT from ipv6 peer" {
			t.Fatalf("client received %q", result.frame)
		}
	case err := <-serverErr:
		t.Fatalf("IPv6 peer failed while writing: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("IPv6 client did not receive the peer frame")
	}

	select {
	case <-serverDone:
	case err := <-serverErr:
		t.Fatalf("IPv6 peer shutdown failed: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("IPv6 peer did not shut down")
	}
}
