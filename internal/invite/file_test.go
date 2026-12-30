package invite

import (
	"crypto/sha256"
	"fmt"
	"testing"

	"f2f/internal/protocol"
)

// TestNewInviteHidesSecretAndKeepsChecksum checks that a new file does not
// store the secret in cleartext and still validates after recovery.
func TestNewInviteHidesSecretAndKeepsChecksum(t *testing.T) {
	const name = "amis"
	const secret = "le soleil brille sur la montagne verte aujourd'hui"
	inv := New(name, secret, "http://127.0.0.1:8080", "")
	if inv.Version != 2 {
		t.Fatalf("version = %d", inv.Version)
	}
	if inv.Secret == secret {
		t.Fatal("secret stored in cleartext")
	}
	if err := inv.Validate(); err != nil {
		t.Fatal(err)
	}
	got, err := inv.PlainSecret()
	if err != nil || got != secret {
		t.Fatalf("plain secret = %q, err = %v", got, err)
	}
	if inv.ID != protocol.CommunityID(name, secret) {
		t.Fatalf("id = %s", inv.ID)
	}
}

// TestLegacyCleartextInviteStillValidates checks that a version 1 file with
// a cleartext secret remains importable.
func TestLegacyCleartextInviteStillValidates(t *testing.T) {
	const name = "amis"
	const secret = "legacy-secret-with-letters-123"
	sum := sha256.Sum256([]byte(name + "\x00" + secret))
	inv := File{
		Version:  1,
		Name:     name,
		Secret:   secret,
		Checksum: fmt.Sprintf("%x", sum[:8]),
	}
	if err := inv.Validate(); err != nil {
		t.Fatal(err)
	}
	got, err := inv.PlainSecret()
	if err != nil || got != secret {
		t.Fatalf("plain secret = %q, err = %v", got, err)
	}
	id, err := inv.CommunityID()
	if err != nil || id != protocol.CommunityID(name, secret) {
		t.Fatalf("id = %s, err = %v", id, err)
	}
}

// TestInviteKeepsFrozenCommunityID checks that a rotated community keeps the
// identifier written at creation instead of deriving a new one.
func TestInviteKeepsFrozenCommunityID(t *testing.T) {
	const name = "amis"
	original := protocol.CommunityID(name, "original-secret-with-letters")
	inv := New(name, "rotated-secret-with-letters-32", "", original)
	if err := inv.Validate(); err != nil {
		t.Fatal(err)
	}
	id, err := inv.CommunityID()
	if err != nil || id != original {
		t.Fatalf("id = %s, err = %v", id, err)
	}
}
