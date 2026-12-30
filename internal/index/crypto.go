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
	"errors"
	"io"

	"f2f/internal/files"
)

// maxIndexPlain is the largest decompressed file index this client accepts.
// A gzip bomb must not expand past this bound.
const maxIndexPlain = 64 << 20

// maxIndexFiles is the largest file list accepted from one decrypted index.
const maxIndexFiles = 1 << 17

// maxGenericPlain is the largest decompressed wall or poll blob this client accepts.
// A gzip bomb must not expand past this bound.
const maxGenericPlain = 8 << 20

// EncryptFileIndex encrypts a file list with a key derived from the community secret.
// The JSON is gzip-compressed before AES-GCM. The server only ever sees the ciphertext.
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
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(plain); err != nil {
		_ = gz.Close()
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, buf.Bytes(), nil), nil
}

// DecryptFileIndex decrypts a blob produced by EncryptFileIndex.
// An older uncompressed blob is still accepted. A gzip payload is inflated
// only up to maxIndexPlain, and a list longer than maxIndexFiles is refused.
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
	if len(plain) >= 2 && plain[0] == 0x1f && plain[1] == 0x8b {
		gz, gzErr := gzip.NewReader(bytes.NewReader(plain))
		if gzErr != nil {
			return nil, gzErr
		}
		inflated, readErr := io.ReadAll(io.LimitReader(gz, maxIndexPlain+1))
		closeErr := gz.Close()
		if readErr != nil {
			return nil, readErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if len(inflated) > maxIndexPlain {
			return nil, errors.New("index too large")
		}
		plain = inflated
	}
	var metas []files.FileMeta
	if err := json.Unmarshal(plain, &metas); err != nil {
		return nil, err
	}
	if len(metas) > maxIndexFiles {
		return nil, errors.New("index too large")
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
	if _, err := gz.Write(plain); err != nil {
		_ = gz.Close()
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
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
	// try gzip first. An older uncompressed blob is still accepted.
	if len(plain) >= 2 && plain[0] == 0x1f && plain[1] == 0x8b {
		gz, gzErr := gzip.NewReader(bytes.NewReader(plain))
		if gzErr != nil {
			return gzErr
		}
		inflated, readErr := io.ReadAll(io.LimitReader(gz, maxGenericPlain+1))
		closeErr := gz.Close()
		if readErr != nil {
			return readErr
		}
		if closeErr != nil {
			return closeErr
		}
		if len(inflated) > maxGenericPlain {
			return errors.New("payload too large")
		}
		plain = inflated
	}
	return json.Unmarshal(plain, dest)
}

func derive(secret string) []byte {
	h := sha256.Sum256([]byte("f2f-index|" + secret))
	return h[:]
}
