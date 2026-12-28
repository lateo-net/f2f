package client

import (
	"crypto/ed25519"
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

// DialPeer attempts a direct TCP connection, performs handshake + nonce exchange,
// and returns a SecureConn if successful. expectedPeerID authenticates the responder.
func DialPeer(endpoint, communitySecret string, id *protocol.PeerIdentity, communityID, expectedPeerID string) (*session.SecureConn, error) {
	if id == nil || !protocol.ValidCommunityID(communityID) || expectedPeerID == "" {
		return nil, fmt.Errorf("invalid handshake identity")
	}
	conn, err := net.DialTimeout("tcp", endpoint, 5*time.Second)
	if err != nil {
		return nil, err
	}
	TuneTCP(conn)
	// Bound both the initial write and the handshake response. The nonce exchange
	// applies its own deadline before the secure session starts.
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		conn.Close()
		return nil, err
	}

	// HELLO
	ts := time.Now().Unix()
	payload := []byte("hello")
	sig := id.Sign(communityID, id.ID, ts, payload)
	msg := fmt.Sprintf("HELLO %s %s %s %d %s\n",
		communityID,
		id.ID,
		base64.StdEncoding.EncodeToString(id.PublicKey),
		ts,
		base64.StdEncoding.EncodeToString(sig),
	)
	if err := writeAll(conn, []byte(msg)); err != nil {
		conn.Close()
		return nil, err
	}

	// The responder signs OK with its own identity and binds both peer IDs.
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	response, err := readBoundedLine(conn, maxHandshakeLineBytes)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("handshake read: %w", err)
	}
	fields := strings.Fields(response)
	if len(fields) != 6 || fields[0] != "OK" || fields[1] != communityID || fields[2] != expectedPeerID {
		conn.Close()
		return nil, fmt.Errorf("bad handshake response")
	}
	pub, err := VerifyPeerKey(fields[2], fields[3])
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("bad responder key: %w", err)
	}
	responseTS, err := strconv.ParseInt(fields[4], 10, 64)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("bad responder timestamp")
	}
	responseSig, err := base64.StdEncoding.DecodeString(fields[5])
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("bad responder signature")
	}
	if !protocol.Verify(pub, communityID, expectedPeerID, responseTS, []byte("ok:"+id.ID), responseSig) {
		conn.Close()
		return nil, fmt.Errorf("bad responder signature")
	}
	conn.SetReadDeadline(time.Time{})

	// Nonce exchange
	localNonce, remoteNonce, err := session.ExchangeNonces(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	sendKey, recvKey := session.DeriveSessionKeys(communitySecret, localNonce, remoteNonce, true)
	sec, err := session.NewSecureConn(conn, sendKey, recvKey)
	if err != nil {
		conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return sec, nil
}

// DialPeerEndpoints tries endpoints in order and returns the first authenticated
// session. The caller supplies private endpoints before public fallbacks.
func DialPeerEndpoints(endpoints []string, communitySecret string, id *protocol.PeerIdentity, communityID, expectedPeerID string) (*session.SecureConn, error) {
	if len(endpoints) == 0 {
		return nil, fmt.Errorf("no peer endpoint")
	}
	var last error
	for _, endpoint := range endpoints {
		sec, err := DialPeer(endpoint, communitySecret, id, communityID, expectedPeerID)
		if err == nil {
			return sec, nil
		}
		last = err
	}
	return nil, last
}

// HandleHandshake reads a HELLO from an incoming connection and verifies it.
// The signed OK response authenticates the responder to the initiating peer.
func HandleHandshake(conn net.Conn, localID *protocol.PeerIdentity) (peerID string, pub ed25519.PublicKey, communityID string, err error) {
	if localID == nil {
		return "", nil, "", fmt.Errorf("local identity is required")
	}
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return "", nil, "", err
	}
	line, err := readBoundedLine(conn, maxHandshakeLineBytes)
	if err != nil {
		return "", nil, "", err
	}
	fields := strings.Fields(line)
	if len(fields) != 6 || fields[0] != "HELLO" {
		return "", nil, "", fmt.Errorf("parse hello")
	}
	communityID = fields[1]
	peerID = fields[2]
	if !protocol.ValidCommunityID(communityID) {
		return "", nil, "", fmt.Errorf("invalid community id")
	}
	pubB64 := fields[3]
	ts, parseErr := strconv.ParseInt(fields[4], 10, 64)
	if parseErr != nil {
		return "", nil, "", fmt.Errorf("bad timestamp")
	}
	pub, err = VerifyPeerKey(peerID, pubB64)
	if err != nil {
		return "", nil, "", err
	}
	sig, err := base64.StdEncoding.DecodeString(fields[5])
	if err != nil {
		return "", nil, "", err
	}
	if !protocol.Verify(pub, communityID, peerID, ts, []byte("hello"), sig) {
		return "", nil, "", fmt.Errorf("bad signature")
	}

	responseTS := time.Now().Unix()
	responseSig := localID.Sign(communityID, localID.ID, responseTS, []byte("ok:"+peerID))
	response := fmt.Sprintf("OK %s %s %s %d %s\n",
		communityID,
		localID.ID,
		base64.StdEncoding.EncodeToString(localID.PublicKey),
		responseTS,
		base64.StdEncoding.EncodeToString(responseSig),
	)
	if err := writeAll(conn, []byte(response)); err != nil {
		return "", nil, "", err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return "", nil, "", err
	}
	return peerID, pub, communityID, nil
}
