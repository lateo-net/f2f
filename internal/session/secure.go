package session

// AES-256-GCM encrypted connections between peers.
// Session key is derived from the community secret and exchanged nonces.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
)

// DeriveKey creates a session key from the community secret and two nonces.
// Both sides must call it with the same secret and the same pair of nonces
// (order does not matter).
func DeriveKey(communitySecret string, nonceA, nonceB []byte) []byte {
	h := sha256.New()
	h.Write([]byte(communitySecret))
	h.Write([]byte{0})
	// sort nonces so both sides get the same key
	if string(nonceA) < string(nonceB) {
		h.Write(nonceA)
		h.Write(nonceB)
	} else {
		h.Write(nonceB)
		h.Write(nonceA)
	}
	return h.Sum(nil) // 32 bytes for AES-256
}

// EncryptRelay encrypts one opaque relay payload with a community-scoped key.
func EncryptRelay(secret, communityID string, plaintext []byte) ([]byte, error) {
	key := DeriveKey(secret, []byte("f2f-relay"), []byte(communityID))
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return append(nonce, aead.Seal(nil, nonce, plaintext, []byte(communityID))...), nil
}

// DecryptRelay opens one payload encrypted for this community's relay queue.
func DecryptRelay(secret, communityID string, ciphertext []byte) ([]byte, error) {
	key := DeriveKey(secret, []byte("f2f-relay"), []byte(communityID))
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) < aead.NonceSize() {
		return nil, fmt.Errorf("relay payload is truncated")
	}
	nonce, body := ciphertext[:aead.NonceSize()], ciphertext[aead.NonceSize():]
	return aead.Open(nil, nonce, body, []byte(communityID))
}

// SecureConn wraps a net.Conn with AES-256-GCM framing.
type SecureConn struct {
	conn net.Conn
	aead cipher.AEAD
	// writeMu keeps the send nonce and the TCP write together.
	// A file upload runs beside other messages on the same connection.
	writeMu sync.Mutex
	// simple counter for nonces (12 bytes)
	sendNonce uint64
	recvNonce uint64
}

func NewSecureConn(conn net.Conn, key []byte) (*SecureConn, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &SecureConn{conn: conn, aead: aead}, nil
}

// WriteMessage sends a length-prefixed encrypted frame.
// Concurrent callers are serialized so two frames cannot share a nonce or split a write.
func (s *SecureConn) WriteMessage(plaintext []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	nonce := make([]byte, 12)
	binary.BigEndian.PutUint64(nonce[4:], s.sendNonce)
	s.sendNonce++

	ciphertext := s.aead.Seal(nil, nonce, plaintext, nil)

	// frame: 4-byte length + 12-byte nonce + ciphertext
	frame := make([]byte, 4+12+len(ciphertext))
	binary.BigEndian.PutUint32(frame[:4], uint32(12+len(ciphertext)))
	copy(frame[4:16], nonce)
	copy(frame[16:], ciphertext)

	_, err := s.conn.Write(frame)
	return err
}

// ReadMessage reads one encrypted frame.
func (s *SecureConn) ReadMessage() ([]byte, error) {
	lenBuf := make([]byte, 4)
	if _, err := io.ReadFull(s.conn, lenBuf); err != nil {
		return nil, err
	}
	length := binary.BigEndian.Uint32(lenBuf)
	if length < 12 || length > 4<<20 { // max 4 MiB
		return nil, fmt.Errorf("invalid frame length %d", length)
	}

	buf := make([]byte, length)
	if _, err := io.ReadFull(s.conn, buf); err != nil {
		return nil, err
	}
	nonce := buf[:12]
	ciphertext := buf[12:]

	plaintext, err := s.aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, err
	}
	s.recvNonce++
	return plaintext, nil
}

func (s *SecureConn) Close() error {
	return s.conn.Close()
}

func (s *SecureConn) RemoteAddr() net.Addr {
	return s.conn.RemoteAddr()
}

// ExchangeNonces performs a simple nonce exchange over the raw connection.
// Returns our nonce and the remote nonce.
func ExchangeNonces(conn net.Conn) (local, remote []byte, err error) {
	local = make([]byte, 32)
	if _, err = rand.Read(local); err != nil {
		return nil, nil, err
	}
	if _, err = conn.Write(local); err != nil {
		return nil, nil, err
	}
	remote = make([]byte, 32)
	if _, err = io.ReadFull(conn, remote); err != nil {
		return nil, nil, err
	}
	return local, remote, nil
}
