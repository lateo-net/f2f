package index

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"io"
	"testing"

	"f2f/internal/files"
)

// TestFileIndexRoundTripAndLegacy checks gzip indexes and an older plain blob.
func TestFileIndexRoundTripAndLegacy(t *testing.T) {
	metas := []files.FileMeta{{Name: "album/track.flac", Size: 8, Hash: "abc"}}
	blob, err := EncryptFileIndex("community-secret", metas)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecryptFileIndex("community-secret", blob)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != metas[0].Name {
		t.Fatalf("got %+v", got)
	}

	plain, err := json.Marshal(metas)
	if err != nil {
		t.Fatal(err)
	}
	legacy := sealLegacyIndex(t, "community-secret", plain)
	got, err = DecryptFileIndex("community-secret", legacy)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Hash != "abc" {
		t.Fatalf("legacy %+v", got)
	}
}

// sealLegacyIndex encrypts plain JSON the way older clients published an index.
func sealLegacyIndex(t *testing.T, secret string, plain []byte) []byte {
	t.Helper()
	block, err := aes.NewCipher(derive(secret))
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		t.Fatal(err)
	}
	return aead.Seal(nonce, nonce, plain, nil)
}
