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

func TestValidPeerIDAndKeyMatch(t *testing.T) {
	id, err := NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if !ValidPeerID(id.ID) || !PeerMatchesKey(id.PublicKey, id.ID) {
		t.Fatal("fresh identity should match its key")
	}
	if ValidPeerID("short") || ValidPeerID("zzzzzzzz") || PeerMatchesKey(id.PublicKey, "abcdabcd") {
		t.Fatal("a foreign or non-hex id was accepted")
	}
	again, err := IdentityFromPrivate(id.PrivateKey)
	if err != nil || again.ID != id.ID {
		t.Fatalf("rebuild %v %v", again, err)
	}
}

func TestModerationPayload(t *testing.T) {
	if !ValidModLevel("censor") || ValidModLevel("drop") {
		t.Fatal("level allowlist")
	}
	if ModRank("ban") <= ModRank("warn") {
		t.Fatal("rank")
	}
	if ModSignPayload("warn", "règle") != "warn\nrègle" {
		t.Fatal("payload")
	}
	if MaxModPromptRunes != 2048 {
		t.Fatal("prompt cap")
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

// TestVerifyAtKeepsFreshnessAtReceipt checks that a signature fresh when the
// request arrived stays acceptable after a long upload.
func TestVerifyAtKeepsFreshnessAtReceipt(t *testing.T) {
	id, err := NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	cid := CommunityID("test", "secret-fort-123456789")
	received := time.Now()
	ts := received.Unix()
	sig := id.Sign(cid, id.ID, ts, []byte("hello"))
	if !VerifyAt(id.PublicKey, cid, id.ID, ts, []byte("hello"), sig, received) {
		t.Fatal("signature fresh at receipt was rejected")
	}
	if VerifyAt(id.PublicKey, cid, id.ID, ts, []byte("hello"), sig, received.Add(301*time.Second)) {
		t.Fatal("signature accepted after the freshness window")
	}
}

// TestValidCommunityID checks the canonical network representation.
func TestValidCommunityID(t *testing.T) {
	id := CommunityID("test", "secret-fort-123456789")
	if !ValidCommunityID(id) {
		t.Fatal("generated community id was rejected")
	}
	for _, bad := range []string{"", "short", id + "00", " zz" + id[3:]} {
		if ValidCommunityID(bad) {
			t.Errorf("invalid community id %q accepted", bad)
		}
	}
}

// TestVerifyRejectsMalformedKeyMaterial checks that Ed25519 cannot panic.
func TestVerifyRejectsMalformedKeyMaterial(t *testing.T) {
	id, err := NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	cid := CommunityID("test", "secret-fort-123456789")
	ts := time.Now().Unix()
	sig := id.Sign(cid, id.ID, ts, nil)
	if Verify(id.PublicKey[:1], cid, id.ID, ts, nil, sig) {
		t.Fatal("short public key accepted")
	}
	if Verify(id.PublicKey, cid, id.ID, ts, nil, []byte("short")) {
		t.Fatal("short signature accepted")
	}
}
