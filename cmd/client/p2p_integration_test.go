package main

import (
	"net"
	"testing"
	"time"

	clientapi "f2f/internal/client"
	"f2f/internal/protocol"
	"f2f/internal/session"
)

// TestPeerConnectionExchangesChatFrames verifies that a real client session is
// installed and carries chat frames in both directions between two peers.
func TestPeerConnectionExchangesChatFrames(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	remote, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	stopRemote := func() {
		select {
		case <-done:
		default:
			close(done)
		}
	}
	defer func() {
		stopRemote()
		_ = ln.Close()
		c.mu.Lock()
		sec := c.revokeDirectConnLocked(remote.ID, communityID)
		c.mu.Unlock()
		if sec != nil {
			_ = sec.Close()
		}
	}()

	c.mu.Lock()
	comm := c.config.Communities[0]
	server := "http://127.0.0.1:1"
	c.config.ServerURL = server
	c.peers[communityID] = []PeerView{{PeerID: remote.ID, Endpoint: ln.Addr().String()}}
	c.peerListOK[communityID] = true
	generation := c.configGeneration
	c.mu.Unlock()
	key := communityID + "|" + remote.ID

	remoteSecCh := make(chan *session.SecureConn, 1)
	receivedCh := make(chan []byte, 1)
	remoteErrCh := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			remoteErrCh <- err
			return
		}
		defer conn.Close()
		if _, _, _, err := clientapi.HandleHandshake(conn, remote); err != nil {
			remoteErrCh <- err
			return
		}
		localNonce, remoteNonce, err := session.ExchangeNonces(conn)
		if err != nil {
			remoteErrCh <- err
			return
		}
		sendKey, recvKey := session.DeriveSessionKeys(comm.Secret, localNonce, remoteNonce, false)
		sec, err := session.NewSecureConn(conn, sendKey, recvKey)
		if err != nil {
			remoteErrCh <- err
			return
		}
		remoteSecCh <- sec
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		for {
			msg, err := sec.ReadMessage()
			if err != nil {
				remoteErrCh <- err
				return
			}
			// Profile and other control frames may precede the chat frame.
			if string(msg) == "CHAT hello from client" {
				receivedCh <- msg
				break
			}
		}
		if err := sec.WriteMessage([]byte("CHAT hello from remote")); err != nil {
			remoteErrCh <- err
			return
		}
		<-done
		remoteErrCh <- nil
	}()

	go c.connectPeer(comm, remote.ID, []string{ln.Addr().String()}, server, key, generation)

	select {
	case <-remoteSecCh:
	case err := <-remoteErrCh:
		t.Fatalf("remote handshake failed: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("remote peer did not complete the handshake")
	}

	var clientSec *session.SecureConn
	deadline := time.Now().Add(5 * time.Second)
	for clientSec == nil {
		c.mu.RLock()
		clientSec = c.conns[remote.ID]
		c.mu.RUnlock()
		if clientSec != nil {
			break
		}
		select {
		case err := <-remoteErrCh:
			t.Fatalf("remote peer failed during session installation: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("client did not install the direct session")
		}
		time.Sleep(10 * time.Millisecond)
	}

	if err := c.writeDirectMessage(remote.ID, communityID, clientSec, []byte("CHAT hello from client")); err != nil {
		t.Fatalf("client could not write to the peer: %v", err)
	}
	select {
	case got := <-receivedCh:
		if string(got) != "CHAT hello from client" {
			t.Fatalf("peer received %q", got)
		}
	case err := <-remoteErrCh:
		t.Fatalf("remote peer failed while reading: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("peer did not receive the client frame")
	}

	deadline = time.Now().Add(5 * time.Second)
	for {
		c.mu.RLock()
		messages := append([]ChatMsg(nil), c.chat[communityID]...)
		c.mu.RUnlock()
		found := false
		for _, msg := range messages {
			if msg.From == remote.ID && msg.Text == "hello from remote" {
				found = true
				break
			}
		}
		if found {
			break
		}
		select {
		case err := <-remoteErrCh:
			t.Fatalf("remote peer failed while writing: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("client did not process the peer frame")
		}
		time.Sleep(10 * time.Millisecond)
	}

	stopRemote()
	select {
	case err := <-remoteErrCh:
		if err != nil {
			t.Fatalf("remote peer shutdown failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("remote peer did not shut down")
	}
}
