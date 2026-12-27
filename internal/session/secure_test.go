package session

import (
	"bytes"
	"net"
	"sync"
	"testing"
	"time"
)

// recordingConn records writes so a test can replay an exact valid frame.
type recordingConn struct {
	net.Conn
	mu      sync.Mutex
	written bytes.Buffer
}

// Write records and forwards one write.
func (c *recordingConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _ = c.written.Write(p)
	return c.Conn.Write(p)
}

// Written returns a snapshot of the recorded bytes.
func (c *recordingConn) Written() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.written.Bytes()...)
}

// newSessionPair creates two ends with matching directional keys.
func newSessionPair(t *testing.T) (*SecureConn, *SecureConn, *recordingConn, net.Conn) {
	t.Helper()
	left, right := net.Pipe()
	nonceA := bytes.Repeat([]byte{1}, 32)
	nonceB := bytes.Repeat([]byte{2}, 32)
	sendA, recvA := DeriveSessionKeys("secret-fort-123456789", nonceA, nonceB, true)
	sendB, recvB := DeriveSessionKeys("secret-fort-123456789", nonceB, nonceA, false)
	recorder := &recordingConn{Conn: left}
	a, err := NewSecureConn(recorder, sendA, recvA)
	if err != nil {
		left.Close()
		right.Close()
		t.Fatal(err)
	}
	b, err := NewSecureConn(right, sendB, recvB)
	if err != nil {
		left.Close()
		right.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		a.Close()
		b.Close()
	})
	return a, b, recorder, right
}

// TestDeriveSessionKeysDirections checks that each direction uses its own key.
func TestDeriveSessionKeysDirections(t *testing.T) {
	nonceA := bytes.Repeat([]byte{1}, 32)
	nonceB := bytes.Repeat([]byte{2}, 32)
	sendA, recvA := DeriveSessionKeys("secret", nonceA, nonceB, true)
	sendB, recvB := DeriveSessionKeys("secret", nonceB, nonceA, false)
	if len(sendA) != 32 || len(recvA) != 32 || len(sendB) != 32 || len(recvB) != 32 {
		t.Fatal("session keys must remain AES-256 sized")
	}
	if !bytes.Equal(sendA, recvB) || !bytes.Equal(recvA, sendB) {
		t.Fatal("the two endpoints did not derive matching directional keys")
	}
	if bytes.Equal(sendA, recvA) {
		t.Fatal("send and receive keys must be distinct")
	}
}

// TestSecureConnRejectsReplay checks that a valid frame cannot be replayed.
func TestSecureConnRejectsReplay(t *testing.T) {
	a, b, recorder, _ := newSessionPair(t)
	writeErr := make(chan error, 1)
	go func() { writeErr <- a.WriteMessage([]byte("first")) }()
	msg, err := b.ReadMessage()
	if err != nil {
		t.Fatalf("legitimate frame rejected: %v", err)
	}
	if string(msg) != "first" {
		t.Fatalf("unexpected plaintext %q", msg)
	}
	if err := <-writeErr; err != nil {
		t.Fatal(err)
	}

	frame := recorder.Written()
	go func() {
		_, err := recorder.Conn.Write(frame)
		writeErr <- err
	}()
	if _, err := b.ReadMessage(); err == nil {
		t.Fatal("replayed frame was accepted")
	}
	if err := <-writeErr; err != nil {
		t.Fatal(err)
	}
}

// TestWriteMessageRejectsOversizedPlaintextBeforeSeal checks that an oversized
// frame is refused without writing bytes or consuming a send nonce.
func TestWriteMessageRejectsOversizedPlaintextBeforeSeal(t *testing.T) {
	a, _, recorder, _ := newSessionPair(t)
	if err := a.WriteMessage(make([]byte, 4<<20)); err == nil {
		t.Fatal("oversized plaintext frame was accepted")
	}
	if got := len(recorder.Written()); got != 0 {
		t.Fatalf("oversized frame wrote %d bytes", got)
	}
	if a.sendNonce != 0 {
		t.Fatalf("rejected frame advanced send nonce to %d", a.sendNonce)
	}
}

// TestWriteMessageDeadlineInterruptsBlockedWrite verifies that a peer which
// stops reading cannot leave a frame write blocked forever.
func TestWriteMessageDeadlineInterruptsBlockedWrite(t *testing.T) {
	a, _, _, _ := newSessionPair(t)
	done := make(chan error, 1)
	go func() { done <- a.writeMessage([]byte("blocked"), 50*time.Millisecond) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("blocked frame write unexpectedly succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked frame write ignored its deadline")
	}
}

// TestSecureConnRejectsEqualKeys prevents accidental shared-direction setup.
func TestSecureConnRejectsEqualKeys(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	key := bytes.Repeat([]byte{7}, 32)
	if _, err := NewSecureConn(left, key, key); err == nil {
		t.Fatal("identical directional keys were accepted")
	}
}
