package update

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"testing"
)

func TestManifestSignatureAndChannel(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(Manifest{
		Channel: ChannelStable,
		Commit:  "e666e18abcd",
		Date:    "2026-12-28",
		Seq:     1,
		Files: map[string]File{
			"f2f-client-linux-amd64": {SHA256: FileDigest([]byte("client")), Size: 6},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, body)
	if err := VerifyManifest(body, sig, pub); err != nil {
		t.Fatal(err)
	}
	if err := VerifyManifest(body, sig, pub[:]); err != nil {
		t.Fatal(err)
	}
	bad := append([]byte(nil), sig...)
	bad[0] ^= 0xff
	if err := VerifyManifest(body, bad, pub); err == nil {
		t.Fatal("bad signature accepted")
	}
	if _, err := ParseManifest(body, ChannelUnstable); err == nil {
		t.Fatal("channel mismatch accepted")
	}
	m, err := ParseManifest(body, ChannelStable)
	if err != nil || m.Commit != "e666e18abcd" {
		t.Fatalf("parse: %+v %v", m, err)
	}
}

func TestManifestAcceptsClientUpToCap(t *testing.T) {
	body, err := json.Marshal(Manifest{
		Channel: ChannelUnstable,
		Commit:  "97ca4900",
		Date:    "2026-12-29",
		Seq:     1,
		Files: map[string]File{
			"f2f-client-linux-amd64": {SHA256: FileDigest([]byte("client")), Size: MaxBinaryBytes},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseManifest(body, ChannelUnstable); err != nil {
		t.Fatal(err)
	}
	body, err = json.Marshal(Manifest{
		Channel: ChannelUnstable,
		Commit:  "97ca4900",
		Date:    "2026-12-29",
		Seq:     1,
		Files: map[string]File{
			"f2f-client-linux-amd64": {SHA256: FileDigest([]byte("client")), Size: MaxBinaryBytes + 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseManifest(body, ChannelUnstable); err == nil {
		t.Fatal("oversized client accepted")
	}
}

func TestClientFileNames(t *testing.T) {
	if ClientFile("linux", "amd64") != "f2f-client-linux-amd64" {
		t.Fatal(ClientFile("linux", "amd64"))
	}
	if ClientFile("windows", "amd64") != "f2f-client-windows-amd64.exe" {
		t.Fatal(ClientFile("windows", "amd64"))
	}
	if ClientFile("darwin", "arm64") != "f2f-client-darwin-arm64" {
		t.Fatal(ClientFile("darwin", "arm64"))
	}
}

func TestServerFileNames(t *testing.T) {
	name, err := ServerFile("linux", "amd64")
	if err != nil || name != "f2f-server-linux-amd64" {
		t.Fatalf("linux: %q %v", name, err)
	}
	if _, err := ServerFile("freebsd", "arm64"); err == nil {
		t.Fatal("freebsd server accepted")
	}
	if _, err := ServerFile("windows", "amd64"); err == nil {
		t.Fatal("windows server accepted")
	}
}

func TestManifestRequiresSeq(t *testing.T) {
	body, err := json.Marshal(Manifest{
		Channel: ChannelUnstable,
		Commit:  "97ca4900",
		Date:    "2026-12-29",
		Files: map[string]File{
			"f2f-client-linux-amd64": {SHA256: FileDigest([]byte("client")), Size: 6},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseManifest(body, ChannelUnstable); err == nil {
		t.Fatal("manifest without seq accepted")
	}
}

func TestManifestAcceptsLinuxServers(t *testing.T) {
	files := map[string]File{
		"f2f-client-linux-amd64": {SHA256: FileDigest([]byte("client")), Size: 6},
		"f2f-server-linux-amd64": {SHA256: FileDigest([]byte("server")), Size: 6},
		"f2f-server-linux-arm64": {SHA256: FileDigest([]byte("server")), Size: 6},
	}
	body, err := json.Marshal(Manifest{
		Channel: ChannelUnstable,
		Commit:  "97ca4900",
		Date:    "2026-12-29",
		Seq:     1,
		Files:   files,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseManifest(body, ChannelUnstable); err != nil {
		t.Fatal(err)
	}
}
