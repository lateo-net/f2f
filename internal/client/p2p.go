package client

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/session"
)

// handshakeWait bounds one direct-session handshake, including the challenge.
const handshakeWait = 8 * time.Second

// challengeBytes is the responder nonce signed by both peers.
const challengeBytes = 32

const maxHandshakeLineBytes = 16 * 1024

// tcpKeepAliveIdle is how long a quiet peer link waits before the first probe.
const tcpKeepAliveIdle = 8 * time.Second

// tcpKeepAliveInterval is the gap between unanswered keepalive probes.
const tcpKeepAliveInterval = 8 * time.Second

// tcpKeepAliveCount is how many unanswered probes close a silent link.
// Four probes after the idle wait detect a dead path in about 40 seconds.
const tcpKeepAliveCount = 4

// TuneTCP prepares a peer socket for interactive traffic and dead-link detection.
// Keepalive probes start after a short idle period so a silently dropped path
// fails the session instead of waiting for the operating-system default.
func TuneTCP(conn net.Conn) {
	tc, ok := conn.(*net.TCPConn)
	if !ok {
		return
	}
	_ = tc.SetNoDelay(true)
	_ = tc.SetReadBuffer(1 << 20)  // 1 MiB
	_ = tc.SetWriteBuffer(1 << 20) // 1 MiB
	_ = tc.SetKeepAliveConfig(net.KeepAliveConfig{
		Enable:   true,
		Idle:     tcpKeepAliveIdle,
		Interval: tcpKeepAliveInterval,
		Count:    tcpKeepAliveCount,
	})
}

// readBoundedLine reads one line without reading beyond its newline.
// The byte-at-a-time read is deliberate: the following nonce exchange must
// still see every byte that arrives after the handshake line.
func readBoundedLine(conn net.Conn, max int) (string, error) {
	if max <= 0 {
		return "", fmt.Errorf("invalid line limit")
	}
	var line strings.Builder
	one := []byte{0}
	for line.Len() < max {
		if _, err := io.ReadFull(conn, one); err != nil {
			return "", err
		}
		line.WriteByte(one[0])
		if one[0] == '\n' {
			return line.String(), nil
		}
	}
	return "", fmt.Errorf("handshake line exceeds %d bytes", max)
}

// writeAll writes the complete buffer or returns an error.
func writeAll(conn net.Conn, data []byte) error {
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

// DialPeer attempts a direct TCP connection, completes the challenged handshake,
// and returns a SecureConn. expectedPeerID authenticates the responder.
// communitySecret must be present so a caller without the community cannot dial;
// it is not signed and does not enter the session keys.
func DialPeer(endpoint, communitySecret string, id *protocol.PeerIdentity, communityID, expectedPeerID string) (*session.SecureConn, error) {
	if id == nil || !protocol.ValidCommunityID(communityID) || expectedPeerID == "" || communitySecret == "" {
		return nil, fmt.Errorf("invalid handshake identity")
	}
	conn, err := net.DialTimeout("tcp", endpoint, 5*time.Second)
	if err != nil {
		return nil, err
	}
	TuneTCP(conn)
	if err := conn.SetDeadline(time.Now().Add(handshakeWait)); err != nil {
		conn.Close()
		return nil, err
	}

	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		conn.Close()
		return nil, err
	}
	ephB64 := base64.StdEncoding.EncodeToString(eph.PublicKey().Bytes())
	ts := time.Now().Unix()
	sig := id.Sign(communityID, id.ID, ts, []byte("hello|"+ephB64))
	msg := fmt.Sprintf("HELLO %s %s %s %d %s %s\n",
		communityID,
		id.ID,
		base64.StdEncoding.EncodeToString(id.PublicKey),
		ts,
		ephB64,
		base64.StdEncoding.EncodeToString(sig),
	)
	if err := writeAll(conn, []byte(msg)); err != nil {
		conn.Close()
		return nil, err
	}

	line, err := readBoundedLine(conn, maxHandshakeLineBytes)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("handshake read: %w", err)
	}
	fields := strings.Fields(line)
	if len(fields) != 5 || fields[0] != "CHALLENGE" {
		conn.Close()
		return nil, fmt.Errorf("bad handshake response")
	}
	challenge, err := base64.StdEncoding.DecodeString(fields[1])
	if err != nil || len(challenge) != challengeBytes {
		conn.Close()
		return nil, fmt.Errorf("bad challenge")
	}
	remoteEph, err := parseEph(fields[2])
	if err != nil {
		conn.Close()
		return nil, err
	}
	challengeTS, err := strconv.ParseInt(fields[3], 10, 64)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("bad responder timestamp")
	}
	// The responder identity is not on the challenge line. The following OK
	// names it, and this signature is checked again once that identity is known.
	challengeSig, err := base64.StdEncoding.DecodeString(fields[4])
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("bad responder signature")
	}

	authTS := time.Now().Unix()
	auth := id.Sign(communityID, id.ID, authTS, []byte(authPayload(fields[1], ephB64, fields[2], expectedPeerID)))
	if err := writeAll(conn, []byte(fmt.Sprintf("AUTH %d %s\n", authTS, base64.StdEncoding.EncodeToString(auth)))); err != nil {
		conn.Close()
		return nil, err
	}

	response, err := readBoundedLine(conn, maxHandshakeLineBytes)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("handshake read: %w", err)
	}
	okFields := strings.Fields(response)
	if len(okFields) != 6 || okFields[0] != "OK" || okFields[1] != communityID || okFields[2] != expectedPeerID {
		conn.Close()
		return nil, fmt.Errorf("bad handshake response")
	}
	pub, err := VerifyPeerKey(okFields[2], okFields[3])
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("bad responder key: %w", err)
	}
	responseTS, err := strconv.ParseInt(okFields[4], 10, 64)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("bad responder timestamp")
	}
	responseSig, err := base64.StdEncoding.DecodeString(okFields[5])
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("bad responder signature")
	}
	if !protocol.Verify(pub, communityID, expectedPeerID, challengeTS, []byte(challengePayload(fields[1], ephB64, fields[2], id.ID)), challengeSig) {
		conn.Close()
		return nil, fmt.Errorf("bad responder signature")
	}
	if !protocol.Verify(pub, communityID, expectedPeerID, responseTS, []byte(okPayload(fields[1], ephB64, fields[2], id.ID)), responseSig) {
		conn.Close()
		return nil, fmt.Errorf("bad responder signature")
	}

	shared, err := eph.ECDH(remoteEph)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("session agreement failed")
	}
	sendKey, recvKey := session.DeriveSessionKeysFromShared(shared, communityID, id.ID, expectedPeerID, true)
	sec, err := session.NewSecureConn(conn, sendKey, recvKey)
	if err != nil {
		conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return sec, nil
}

// HandshakeMismatch reports a handshake that reached the peer and then failed
// because the other side does not speak this direct-link protocol. Only a
// shape failure counts: a wrong reply line, an unreadable HELLO, or a bad
// challenge. A signature, timestamp, or authentication failure stays
// retryable, because clock skew or a tampered packet is not a protocol change.
// A dial error or a closed socket also stays retryable.
func HandshakeMismatch(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, part := range []string{
		"bad handshake response",
		"parse hello",
		"bad challenge",
	} {
		if strings.Contains(msg, part) {
			return true
		}
	}
	return false
}

// DialPeerEndpoints tries endpoints in order and returns the first authenticated
// session. The caller supplies private endpoints before public fallbacks.
// A protocol mismatch is kept even if a later endpoint only fails to dial,
// so the caller can stop retrying that peer.
func DialPeerEndpoints(endpoints []string, communitySecret string, id *protocol.PeerIdentity, communityID, expectedPeerID string) (*session.SecureConn, error) {
	if len(endpoints) == 0 {
		return nil, fmt.Errorf("no peer endpoint")
	}
	var last error
	var mismatch error
	for _, endpoint := range endpoints {
		sec, err := DialPeer(endpoint, communitySecret, id, communityID, expectedPeerID)
		if err == nil {
			return sec, nil
		}
		last = err
		if mismatch == nil && HandshakeMismatch(err) {
			mismatch = err
		}
	}
	if mismatch != nil {
		return nil, mismatch
	}
	return nil, last
}

// PeerHandshake is an incoming HELLO that has been verified and not yet answered.
// The caller checks admission, then Finish completes the challenge and session keys.
type PeerHandshake struct {
	PeerID      string
	PublicKey   ed25519.PublicKey
	CommunityID string
	localID     *protocol.PeerIdentity
	remoteEph   string
}

// BeginHandshake reads and verifies an incoming HELLO.
// It does not answer, so the caller can refuse the peer before the challenge.
func BeginHandshake(conn net.Conn, localID *protocol.PeerIdentity) (*PeerHandshake, error) {
	if localID == nil {
		return nil, fmt.Errorf("local identity is required")
	}
	if err := conn.SetDeadline(time.Now().Add(handshakeWait)); err != nil {
		return nil, err
	}
	line, err := readBoundedLine(conn, maxHandshakeLineBytes)
	if err != nil {
		return nil, err
	}
	fields := strings.Fields(line)
	if len(fields) != 7 || fields[0] != "HELLO" {
		return nil, fmt.Errorf("parse hello")
	}
	communityID := fields[1]
	peerID := fields[2]
	if !protocol.ValidCommunityID(communityID) {
		return nil, fmt.Errorf("invalid community id")
	}
	ts, parseErr := strconv.ParseInt(fields[4], 10, 64)
	if parseErr != nil {
		return nil, fmt.Errorf("bad timestamp")
	}
	pub, err := VerifyPeerKey(peerID, fields[3])
	if err != nil {
		return nil, err
	}
	if _, err := parseEph(fields[5]); err != nil {
		return nil, err
	}
	sig, err := base64.StdEncoding.DecodeString(fields[6])
	if err != nil {
		return nil, err
	}
	if !protocol.Verify(pub, communityID, peerID, ts, []byte("hello|"+fields[5]), sig) {
		return nil, fmt.Errorf("bad signature")
	}
	return &PeerHandshake{
		PeerID:      peerID,
		PublicKey:   pub,
		CommunityID: communityID,
		localID:     localID,
		remoteEph:   fields[5],
	}, nil
}

// Finish sends the challenge, checks the initiator proof, and derives session keys.
func (h *PeerHandshake) Finish(conn net.Conn) (sendKey, recvKey []byte, err error) {
	if h == nil || h.localID == nil {
		return nil, nil, fmt.Errorf("handshake is missing")
	}
	if err := conn.SetDeadline(time.Now().Add(handshakeWait)); err != nil {
		return nil, nil, err
	}
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	challenge := make([]byte, challengeBytes)
	if _, err := rand.Read(challenge); err != nil {
		return nil, nil, err
	}
	challengeB64 := base64.StdEncoding.EncodeToString(challenge)
	ephB64 := base64.StdEncoding.EncodeToString(eph.PublicKey().Bytes())
	ts := time.Now().Unix()
	sig := h.localID.Sign(h.CommunityID, h.localID.ID, ts, []byte(challengePayload(challengeB64, h.remoteEph, ephB64, h.PeerID)))
	line := fmt.Sprintf("CHALLENGE %s %s %d %s\n", challengeB64, ephB64, ts, base64.StdEncoding.EncodeToString(sig))
	if err := writeAll(conn, []byte(line)); err != nil {
		return nil, nil, err
	}
	authLine, err := readBoundedLine(conn, maxHandshakeLineBytes)
	if err != nil {
		return nil, nil, err
	}
	authFields := strings.Fields(authLine)
	if len(authFields) != 3 || authFields[0] != "AUTH" {
		return nil, nil, fmt.Errorf("bad handshake auth")
	}
	authTS, err := strconv.ParseInt(authFields[1], 10, 64)
	if err != nil {
		return nil, nil, fmt.Errorf("bad handshake auth")
	}
	authSig, err := base64.StdEncoding.DecodeString(authFields[2])
	if err != nil {
		return nil, nil, fmt.Errorf("bad handshake auth")
	}
	if !protocol.Verify(h.PublicKey, h.CommunityID, h.PeerID, authTS, []byte(authPayload(challengeB64, h.remoteEph, ephB64, h.localID.ID)), authSig) {
		return nil, nil, fmt.Errorf("bad handshake auth")
	}
	okTS := time.Now().Unix()
	okSig := h.localID.Sign(h.CommunityID, h.localID.ID, okTS, []byte(okPayload(challengeB64, h.remoteEph, ephB64, h.PeerID)))
	ok := fmt.Sprintf("OK %s %s %s %d %s\n",
		h.CommunityID,
		h.localID.ID,
		base64.StdEncoding.EncodeToString(h.localID.PublicKey),
		okTS,
		base64.StdEncoding.EncodeToString(okSig),
	)
	if err := writeAll(conn, []byte(ok)); err != nil {
		return nil, nil, err
	}
	remoteEph, err := parseEph(h.remoteEph)
	if err != nil {
		return nil, nil, err
	}
	shared, err := eph.ECDH(remoteEph)
	if err != nil {
		return nil, nil, fmt.Errorf("session agreement failed")
	}
	sendKey, recvKey = session.DeriveSessionKeysFromShared(shared, h.CommunityID, h.PeerID, h.localID.ID, false)
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return nil, nil, err
	}
	return sendKey, recvKey, nil
}

// AcceptHandshake finishes an incoming handshake and returns the secure session.
// Tests use it when no admission check sits between the HELLO and the challenge.
func AcceptHandshake(conn net.Conn, localID *protocol.PeerIdentity) (*session.SecureConn, string, string, error) {
	pending, err := BeginHandshake(conn, localID)
	if err != nil {
		return nil, "", "", err
	}
	sendKey, recvKey, err := pending.Finish(conn)
	if err != nil {
		return nil, "", "", err
	}
	sec, err := session.NewSecureConn(conn, sendKey, recvKey)
	if err != nil {
		return nil, "", "", err
	}
	return sec, pending.PeerID, pending.CommunityID, nil
}

// parseEph decodes one X25519 public key.
func parseEph(raw string) (*ecdh.PublicKey, error) {
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, fmt.Errorf("bad ephemeral key")
	}
	pub, err := ecdh.X25519().NewPublicKey(b)
	if err != nil {
		return nil, fmt.Errorf("bad ephemeral key")
	}
	return pub, nil
}

// challengePayload binds the responder challenge to both ephemeral keys.
func challengePayload(challenge, initiatorEph, responderEph, initiatorID string) string {
	return "challenge|" + challenge + "|" + initiatorEph + "|" + responderEph + "|" + initiatorID
}

// authPayload binds the initiator proof to the challenge and the responder.
func authPayload(challenge, initiatorEph, responderEph, responderID string) string {
	return "auth|" + challenge + "|" + initiatorEph + "|" + responderEph + "|" + responderID
}

// okPayload binds the final responder signature to the same challenge.
func okPayload(challenge, initiatorEph, responderEph, initiatorID string) string {
	return "ok|" + challenge + "|" + initiatorEph + "|" + responderEph + "|" + initiatorID
}
