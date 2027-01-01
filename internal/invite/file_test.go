package invite

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"f2f/internal/protocol"
)

// TestNewInviteHidesEveryFieldAndKeepsChecksum checks that a new file does
// not store the invitation fields in cleartext and still validates after recovery.
func TestNewInviteHidesEveryFieldAndKeepsChecksum(t *testing.T) {
	const name = "amis"
	const secret = "le soleil brille sur la montagne verte aujourd'hui"
	const server = "http://127.0.0.1:8080"
	inv := New(name, secret, server, "")
	if inv.Version != 3 {
		t.Fatalf("version = %d", inv.Version)
	}
	raw, err := json.Marshal(inv)
	if err != nil {
		t.Fatal(err)
	}
	var stored wireFile
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Version != 3 {
		t.Fatalf("stored version = %d", stored.Version)
	}
	if stored.Name == name || stored.Secret == secret || stored.Server == server || stored.ID == inv.ID || stored.Checksum == inv.Checksum {
		t.Fatalf("invite file still stores a clear field: %+v", stored)
	}
	var loaded File
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatal(err)
	}
	if err := loaded.Validate(); err != nil {
		t.Fatal(err)
	}
	got, err := loaded.PlainSecret()
	if err != nil || got != secret {
		t.Fatalf("plain secret = %q, err = %v", got, err)
	}
	if loaded.Name != name || loaded.Server != server {
		t.Fatalf("loaded name = %q, server = %q", loaded.Name, loaded.Server)
	}
	if loaded.ID != protocol.CommunityID(name, secret) {
		t.Fatalf("id = %s", loaded.ID)
	}
}

// TestInviteFieldsDoNotShareOneMask checks that the same text is hidden
// differently in two fields.
func TestInviteFieldsDoNotShareOneMask(t *testing.T) {
	const same = "meme-texte-dans-deux-champs"
	if obfuscateField("name", same) == obfuscateField("secret", same) {
		t.Fatal("name and secret used the same masking")
	}
}

// TestInviteRoundTrip checks that Save and Load recover every field.
func TestInviteRoundTrip(t *testing.T) {
	const name = "amis"
	const secret = "round-trip-secret-with-letters-32"
	inv := New(name, secret, "https://example.test:8443", "")
	path := filepath.Join(t.TempDir(), "amis.f2finvite")
	if err := Save(path, inv); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var stored wireFile
	if err := json.Unmarshal(body, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Name == name || stored.Secret == secret {
		t.Fatalf("saved invite still readable: %s", body)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Name != name || loaded.Secret != secret || loaded.Server != inv.Server || loaded.ID != inv.ID {
		t.Fatalf("loaded = %+v", loaded)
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
	raw, err := json.Marshal(wireFile{
		Version:  1,
		Name:     name,
		Secret:   secret,
		Checksum: fmt.Sprintf("%x", sum[:8]),
	})
	if err != nil {
		t.Fatal(err)
	}
	var loaded File
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatal(err)
	}
	if err := loaded.Validate(); err != nil {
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

// TestLegacyVersion2InviteStillLoads checks that a version 2 file, which
// masks only the secret, remains importable.
func TestLegacyVersion2InviteStillLoads(t *testing.T) {
	const name = "amis"
	const secret = "legacy-v2-secret-with-letters"
	const server = "http://127.0.0.1:8080"
	sum := sha256.Sum256([]byte(name + "\x00" + secret))
	raw, err := json.Marshal(wireFile{
		Version:  2,
		Name:     name,
		Secret:   obfuscateSecret(secret),
		ID:       protocol.CommunityID(name, secret),
		Server:   server,
		Checksum: fmt.Sprintf("%x", sum[:8]),
	})
	if err != nil {
		t.Fatal(err)
	}
	var loaded File
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatal(err)
	}
	if err := loaded.Validate(); err != nil {
		t.Fatal(err)
	}
	if loaded.Name != name || loaded.Secret != secret || loaded.Server != server {
		t.Fatalf("loaded = %+v", loaded)
	}
}

// TestInviteKeepsFrozenCommunityID checks that a rotated community keeps the
// identifier written at creation instead of deriving a new one.
func TestInviteKeepsFrozenCommunityID(t *testing.T) {
	const name = "amis"
	original := protocol.CommunityID(name, "original-secret-with-letters")
	inv := New(name, "rotated-secret-with-letters-32", "", original)
	raw, err := json.Marshal(inv)
	if err != nil {
		t.Fatal(err)
	}
	var loaded File
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatal(err)
	}
	if err := loaded.Validate(); err != nil {
		t.Fatal(err)
	}
	id, err := loaded.CommunityID()
	if err != nil || id != original {
		t.Fatalf("id = %s, err = %v", id, err)
	}
}
