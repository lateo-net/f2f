package client

import (
	"bufio"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"net"
	"strings"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/session"
)

func tuneTCP(conn net.Conn) {
	if tc, ok := conn.(*net.TCPConn); ok {
		tc.SetNoDelay(true)
		tc.SetReadBuffer(1 << 20)  // 1 MiB
		tc.SetWriteBuffer(1 << 20) // 1 MiB
	}
}

// DialPeer attempts a direct TCP connection, performs handshake + nonce exchange,
// and returns a SecureConn if successful.
func DialPeer(endpoint, communitySecret string, id *protocol.PeerIdentity, communityID string) (*session.SecureConn, error) {
	conn, err := net.DialTimeout("tcp", endpoint, 5*time.Second)
	if err != nil {
		return nil, err
	}
	tuneTCP(conn)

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
	if _, err := conn.Write([]byte(msg)); err != nil {
		conn.Close()
		return nil, err
	}

	// Read OK
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	response, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("handshake read: %w", err)
	}
	if !strings.HasPrefix(response, "OK ") {
		conn.Close()
		return nil, fmt.Errorf("bad handshake response")
	}
	conn.SetReadDeadline(time.Time{})

	// Nonce exchange
	localNonce, remoteNonce, err := session.ExchangeNonces(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	key := session.DeriveKey(communitySecret, localNonce, remoteNonce)
	return session.NewSecureConn(conn, key)
}

// HandleHandshake reads a HELLO from an incoming connection and verifies it.
// Returns the remote peer ID, public key and the community ID claimed.
func HandleHandshake(conn net.Conn) (peerID string, pub ed25519.PublicKey, communityID string, err error) {
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return "", nil, "", err
	}
	// Very simple parse: HELLO <community> <peerid> <pubb64> <ts> <sigb64>
	var pubB64, sigB64 string
	var ts int64
	_, err = fmt.Sscanf(line, "HELLO %s %s %s %d %s", &communityID, &peerID, &pubB64, &ts, &sigB64)
	if err != nil {
		return "", nil, "", fmt.Errorf("parse hello: %w", err)
	}

	// Caller should check that communityID is one we belong to
	pub, err = VerifyPeerKey(peerID, pubB64)
	if err != nil {
		return "", nil, "", err
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		return "", nil, "", err
	}
	if !protocol.Verify(pub, communityID, peerID, ts, []byte("hello"), sig) {
		return "", nil, "", fmt.Errorf("bad signature")
	}

	// Reply
	fmt.Fprintf(conn, "OK %s\n", peerID)
	conn.SetReadDeadline(time.Time{})
	return peerID, pub, communityID, nil
}
