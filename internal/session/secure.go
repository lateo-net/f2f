package session

// AES-256-GCM encrypted connections between peers.
// Direct sessions derive keys from an X25519 exchange. Relay payloads still
// use the community secret and exchanged nonces.

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// DeriveKey creates a session key from the community secret and two nonces.
// Both sides must call it with the same secret and the same pair of nonces
// (order does not matter). Relay payloads use this compatibility derivation.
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

// hkdfExtract performs HKDF-Extract with SHA-256.
func hkdfExtract(salt, ikm []byte) []byte {
	h := hmac.New(sha256.New, salt)
	_, _ = h.Write(ikm)
	return h.Sum(nil)
}

// hkdfExpand32 performs the single HKDF-Expand block needed for a 32-byte key.
func hkdfExpand32(prk []byte, info string) []byte {
	h := hmac.New(sha256.New, prk)
	_, _ = h.Write([]byte(info))
	_, _ = h.Write([]byte{1})
	return h.Sum(nil)
}

// DeriveSessionKeysFromShared derives directional keys from an X25519 secret.
// communityID and both peer IDs bind the session. The community secret is not
// an input, so an observer who only knows that secret cannot read the link.
// initiator is true on the dialing side and false on the accepting side.
func DeriveSessionKeysFromShared(shared []byte, communityID, initiatorID, responderID string, initiator bool) (sendKey, recvKey []byte) {
	prk := hkdfExtract([]byte(communityID), shared)
	master := hkdfExpand32(prk, "f2f-p2p-session-v2|"+initiatorID+"|"+responderID)
	initiatorKey := hkdfExpand32(master, "f2f-p2p-initiator-v2")
	responderKey := hkdfExpand32(master, "f2f-p2p-responder-v2")
	if initiator {
		return initiatorKey, responderKey
	}
	return responderKey, initiatorKey
}

// DeriveSessionKeys derives matching directional keys for the two endpoints.
// initiator is true on the dialing side and false on the accepting side.
// The nonces are sorted for the master key, while the role selects the direction.
// Direct peer sessions use DeriveSessionKeysFromShared instead.
func DeriveSessionKeys(communitySecret string, localNonce, remoteNonce []byte, initiator bool) (sendKey, recvKey []byte) {
	first, second := localNonce, remoteNonce
	if bytes.Compare(first, second) > 0 {
		first, second = second, first
	}
	salt := make([]byte, 0, len(first)+len(second))
	salt = append(salt, first...)
	salt = append(salt, second...)
	prk := hkdfExtract(salt, []byte(communitySecret))
	master := hkdfExpand32(prk, "f2f-p2p-session-v1")
	initiatorKey := hkdfExpand32(master, "f2f-p2p-initiator-v1")
	responderKey := hkdfExpand32(master, "f2f-p2p-responder-v1")
	if initiator {
		return initiatorKey, responderKey
	}
	return responderKey, initiatorKey
}

// newAEAD constructs an AES-GCM AEAD from a 32-byte key.
func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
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
	conn     net.Conn
	sendAEAD cipher.AEAD
	recvAEAD cipher.AEAD
	// writeMu keeps the send nonce and the TCP write together.
	// A file upload runs beside other messages on the same connection.
	writeMu sync.Mutex
	// readMu protects the expected receive sequence if a caller reads concurrently.
	readMu    sync.Mutex
	sendNonce uint64
	recvNonce uint64
}

// NewSecureConn creates a connection with distinct send and receive keys.
// Both endpoints must derive their keys with DeriveSessionKeys and opposite roles.
func NewSecureConn(conn net.Conn, sendKey, recvKey []byte) (*SecureConn, error) {
	if bytes.Equal(sendKey, recvKey) {
		return nil, fmt.Errorf("directional keys must differ")
	}
	sendAEAD, err := newAEAD(sendKey)
	if err != nil {
		return nil, err
	}
	recvAEAD, err := newAEAD(recvKey)
	if err != nil {
		return nil, err
	}
	return &SecureConn{conn: conn, sendAEAD: sendAEAD, recvAEAD: recvAEAD}, nil
}

// writeFull writes the complete frame, including when a connection writes partially.
func writeFull(conn net.Conn, data []byte) error {
	for len(data) > 0 {
		n, err := conn.Write(data)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

// secureWriteTimeout bounds one encrypted frame write. Client connection
// revocation and UI state updates may need the global lock while a write is in
// flight, so an unresponsive peer must not be able to hold that lock forever.
const secureWriteTimeout = 30 * time.Second

// WriteMessage sends a length-prefixed encrypted frame.
// Concurrent callers are serialized so two frames cannot share a nonce or split a write.
func (s *SecureConn) WriteMessage(plaintext []byte) error {
	return s.writeMessage(plaintext, secureWriteTimeout)
}

// writeMessage is WriteMessage with an explicit bound, also used by focused
// tests to exercise a blocked connection without waiting for the production timeout.
func (s *SecureConn) writeMessage(plaintext []byte, timeout time.Duration) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if timeout <= 0 {
		return fmt.Errorf("invalid write timeout")
	}
	nonce := make([]byte, 12)
	binary.BigEndian.PutUint64(nonce[4:], s.sendNonce)

	// Check the plaintext before Seal: GCM adds its tag to the allocation, and
	// the frame also carries the 12-byte nonce. Rejecting first avoids creating
	// an oversized ciphertext and leaves the send sequence unchanged.
	maxPlaintext := (4 << 20) - 12 - s.sendAEAD.Overhead()
	if len(plaintext) > maxPlaintext {
		return fmt.Errorf("plaintext frame is too large")
	}
	if err := s.conn.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
		_ = s.conn.Close()
		return fmt.Errorf("set write deadline: %w", err)
	}
	defer func() { _ = s.conn.SetWriteDeadline(time.Time{}) }()

	ciphertext := s.sendAEAD.Seal(nil, nonce, plaintext, nil)
	s.sendNonce++

	// frame: 4-byte length + 12-byte nonce + ciphertext
	frame := make([]byte, 4+12+len(ciphertext))
	binary.BigEndian.PutUint32(frame[:4], uint32(12+len(ciphertext)))
	copy(frame[4:16], nonce)
	copy(frame[16:], ciphertext)

	if err := writeFull(s.conn, frame); err != nil {
		// A partial write must not be retried with a reused nonce.
		_ = s.conn.Close()
		return err
	}
	return nil
}

// ReadMessage reads one encrypted frame and requires the next expected nonce.
func (s *SecureConn) ReadMessage() ([]byte, error) {
	s.readMu.Lock()
	defer s.readMu.Unlock()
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
	expectedNonce := make([]byte, 12)
	binary.BigEndian.PutUint64(expectedNonce[4:], s.recvNonce)
	if !bytes.Equal(nonce, expectedNonce) {
		return nil, fmt.Errorf("unexpected or replayed nonce")
	}

	plaintext, err := s.recvAEAD.Open(nil, nonce, ciphertext, nil)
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
// Returns our nonce and the remote nonce. Both directions have a five-second
// deadline so a peer that stalls cannot leave a handshake goroutine blocked
// forever. The deadline is cleared before returning to the secure session.
func ExchangeNonces(conn net.Conn) (local, remote []byte, err error) {
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return nil, nil, fmt.Errorf("set nonce deadline: %w", err)
	}
	defer conn.SetDeadline(time.Time{})
	local = make([]byte, 32)
	if _, err = rand.Read(local); err != nil {
		return nil, nil, err
	}
	if err = writeFull(conn, local); err != nil {
		return nil, nil, err
	}
	remote = make([]byte, 32)
	if _, err = io.ReadFull(conn, remote); err != nil {
		return nil, nil, err
	}
	return local, remote, nil
}
