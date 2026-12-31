package protocol

// CommunityID = SHA-256(name || "\0" || secret).
// All server operations are strictly scoped by CommunityID.
// Peers authenticate with Ed25519 signatures; the server never sees the secret.

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// CommunityID returns the opaque community identifier.
// Same name+secret always produces the same ID. Different secrets → different IDs.
func CommunityID(name, secret string) string {
	h := sha256.New()
	h.Write([]byte(name))
	h.Write([]byte{0})
	h.Write([]byte(secret))
	return hex.EncodeToString(h.Sum(nil))
}

// validHashID reports whether id is a canonical lowercase SHA-256 hex identifier.
func validHashID(id string) bool {
	if len(id) != sha256.Size*2 {
		return false
	}
	decoded, err := hex.DecodeString(id)
	if err != nil || len(decoded) != sha256.Size {
		return false
	}
	return hex.EncodeToString(decoded) == id
}

// ValidCommunityID reports whether id is a canonical SHA-256 community identifier.
// Network boundaries use this check before logging or slicing an identifier.
func ValidCommunityID(id string) bool {
	return validHashID(id)
}

// ValidPeerIDHash reports whether id is a canonical SHA-256 peer identifier.
// The older ValidPeerID helper remains available for UI prefix matching.
func ValidPeerIDHash(id string) bool {
	return validHashID(id)
}

// PeerIdentity holds a peer's long-term key.
type PeerIdentity struct {
	PublicKey  ed25519.PublicKey
	PrivateKey ed25519.PrivateKey
	ID         string // hex(sha256(public))
}

// ValidPeerID accepts a hex peer id between 8 and 128 characters.
func ValidPeerID(id string) bool {
	if len(id) < 8 || len(id) > 128 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}

// PeerMatchesKey reports that peerID is the hex SHA-256 of the signing public key.
// A signature alone accepts any id the key signs over, so a caller could name someone else.
func PeerMatchesKey(pub ed25519.PublicKey, peerID string) bool {
	if len(pub) != ed25519.PublicKeySize || peerID == "" {
		return false
	}
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:]) == peerID
}

// IdentityFromPrivate rebuilds a peer identity from a stored Ed25519 private key.
func IdentityFromPrivate(raw []byte) (*PeerIdentity, error) {
	if len(raw) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("length %d", len(raw))
	}
	priv := ed25519.PrivateKey(append([]byte(nil), raw...))
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("private key unreadable")
	}
	sum := sha256.Sum256(pub)
	return &PeerIdentity{
		PublicKey:  pub,
		PrivateKey: priv,
		ID:         hex.EncodeToString(sum[:]),
	}, nil
}

// NewPeerIdentity generates a new Ed25519 key pair and peer ID.
func NewPeerIdentity() (*PeerIdentity, error) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		return nil, err
	}
	id := sha256.Sum256(pub)
	return &PeerIdentity{
		PublicKey:  pub,
		PrivateKey: priv,
		ID:         hex.EncodeToString(id[:]),
	}, nil
}

// Sign creates a signature over communityID||peerID||timestamp||payload.
// Sign creates an Ed25519 signature over the canonical message.
func (p *PeerIdentity) Sign(communityID, peerID string, ts int64, payload []byte) []byte {
	if p == nil || len(p.PrivateKey) != ed25519.PrivateKeySize {
		return nil
	}
	msg := signatureMessage(communityID, peerID, ts, payload)
	return ed25519.Sign(p.PrivateKey, msg)
}

// Verify checks an Ed25519 signature and timestamp freshness.
// The accepted clock skew is asymmetric: 300 seconds in the past and 60 seconds
// in the future, matching the preserved protocol constants.
func Verify(pub ed25519.PublicKey, communityID, peerID string, ts int64, payload, sig []byte) bool {
	return VerifyAt(pub, communityID, peerID, ts, payload, sig, time.Now())
}

// VerifyAt checks an Ed25519 signature and timestamp freshness at a chosen time.
// A long upload can use the time the request arrived, so a signature that was
// fresh then is not rejected only because the body took longer to read.
func VerifyAt(pub ed25519.PublicKey, communityID, peerID string, ts int64, payload, sig []byte, at time.Time) bool {
	if len(pub) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize {
		return false
	}
	if at.Unix()-ts > 300 || ts-at.Unix() > 60 {
		return false // asymmetric freshness: 300 seconds past, 60 seconds future
	}
	msg := signatureMessage(communityID, peerID, ts, payload)
	return ed25519.Verify(pub, msg, sig)
}

func signatureMessage(communityID, peerID string, ts int64, payload []byte) []byte {
	return []byte(fmt.Sprintf("%s|%s|%d|%s", communityID, peerID, ts, payload))
}

// TemplateScope is the community id signed for a global theme action.
// A theme is not tied to one community. The word is long enough for the
// signature-failure path, which reads the first eight characters.
const TemplateScope = "templates"

// TemplateReportPayload is the signed text for reporting one theme.
func TemplateReportPayload(id string) string {
	return "template-report|" + id
}

// TemplateRemovePayload is the signed text for deleting one reported theme.
func TemplateRemovePayload(id string) string {
	return "template-remove|" + id
}

// TemplateIgnorePayload is the signed text for dismissing reports of one theme.
// The theme itself stays. A later report can list it again.
func TemplateIgnorePayload(id string) string {
	return "template-ignore|" + id
}

// TemplateReportsPayload is the signed text for reading theme reports.
func TemplateReportsPayload() string {
	return "template-reports"
}

// TemplateRolePayload is the signed text for asking whether this peer may moderate themes.
func TemplateRolePayload() string {
	return "template-role"
}

// TemplateUploadPayload is the signed text for sending one theme.
// id is the theme id, so the signature names the page that was uploaded.
func TemplateUploadPayload(id string) string {
	return "template-upload|" + id
}

var ErrBadSignature = errors.New("invalid signature or timestamp")
