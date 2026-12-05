package index

// Encrypts file metadata so the server only stores opaque blobs.
// Key = SHA-256("f2f-index|" + community_secret).

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"io"

	"f2f/internal/files"
)

// EncryptFileIndex encrypts a file list with a key derived from the community secret.
// The server only ever sees the ciphertext.
func EncryptFileIndex(secret string, metas []files.FileMeta) ([]byte, error) {
	key := derive(secret)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	plain, err := json.Marshal(metas)
	if err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, plain, nil), nil
}

// DecryptFileIndex decrypts a blob produced by EncryptFileIndex.
func DecryptFileIndex(secret string, blob []byte) ([]files.FileMeta, error) {
	key := derive(secret)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(blob) < aead.NonceSize() {
		return nil, io.ErrUnexpectedEOF
	}
	nonce, ct := blob[:aead.NonceSize()], blob[aead.NonceSize():]
	plain, err := aead.Open(nil, nonce, ct, nil)
	if err != nil {
		return nil, err
	}
	var metas []files.FileMeta
	if err := json.Unmarshal(plain, &metas); err != nil {
		return nil, err
	}
	return metas, nil
}

// EncryptWall encrypts a list of wall messages with the community secret.
func EncryptWall(secret string, msgs interface{}) ([]byte, error) {
	return encryptGeneric(secret, msgs)
}

// DecryptWall decrypts a wall blob.
func DecryptWall(secret string, blob []byte, dest interface{}) error {
	return decryptGeneric(secret, blob, dest)
}

func encryptGeneric(secret string, v interface{}) ([]byte, error) {
	key := derive(secret)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	plain, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	gz.Write(plain)
	gz.Close()
	return aead.Seal(nonce, nonce, buf.Bytes(), nil), nil
}

func decryptGeneric(secret string, blob []byte, dest interface{}) error {
	key := derive(secret)
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	if len(blob) < aead.NonceSize() {
		return io.ErrUnexpectedEOF
	}
	nonce, ct := blob[:aead.NonceSize()], blob[aead.NonceSize():]
	plain, err := aead.Open(nil, nonce, ct, nil)
	if err != nil {
		return err
	}
	// try gzip first
	gz, err := gzip.NewReader(bytes.NewReader(plain))
	if err == nil {
		defer gz.Close()
		plain, _ = io.ReadAll(gz)
	}
	return json.Unmarshal(plain, dest)
}

func derive(secret string) []byte {
	h := sha256.Sum256([]byte("f2f-index|" + secret))
	return h[:]
}
