package protocol

import (
	"testing"
	"time"
)

func TestCommunityIDIsolation(t *testing.T) {
	a := CommunityID("amis", "secret-fort-123456789")
	b := CommunityID("amis", "autre-secret-987654321")
	c := CommunityID("travail", "secret-fort-123456789")
	if a == b {
		t.Error("different secrets must produce different CommunityID")
	}
	if a == c {
		t.Error("different names must produce different CommunityID")
	}
	if len(a) != 64 {
		t.Errorf("expected 64 hex chars, got %d", len(a))
	}
}

func TestSignVerify(t *testing.T) {
	id, err := NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	cid := CommunityID("test", "secret-fort-123456789")
	ts := time.Now().Unix()
	sig := id.Sign(cid, id.ID, ts, []byte("hello"))
	if !Verify(id.PublicKey, cid, id.ID, ts, []byte("hello"), sig) {
		t.Error("valid signature rejected")
	}
	if Verify(id.PublicKey, cid, id.ID, 1700000000, []byte("tampered"), sig) {
		t.Error("tampered payload accepted")
	}
}
