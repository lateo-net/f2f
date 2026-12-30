package invite

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"

	"f2f/internal/protocol"
)

// inviteMask is the fixed XOR pad used to hide the community secret in a
// version 2 invitation. It is not a key: anyone who has the client can
// reverse it. The file remains sensitive and must be sent only to a trusted
// person. The pad length is a multiple of 8.
var inviteMask = []byte("f2f-invite-obfuscation-v1-pad!!!")

// File is a portable invitation that can be sent to a friend.
// It contains the minimum data needed to join a community.
// Version 1 stores the secret in cleartext. Version 2 stores an obfuscated
// secret and the stable community identifier. Both versions stay importable.
type File struct {
	Version  int    `json:"v"`
	Name     string `json:"name"`
	Secret   string `json:"secret"`
	ID       string `json:"id,omitempty"`
	Server   string `json:"server,omitempty"`
	Checksum string `json:"checksum"` // sha256 of name||secret to detect corruption
}

// New builds a version 2 invitation. id is the frozen community identifier.
// An empty id is derived from name and secret, which is correct only before
// the first secret rotation.
func New(name, secret, server, id string) *File {
	if id == "" {
		id = protocol.CommunityID(name, secret)
	}
	sum := sha256.Sum256([]byte(name + "\x00" + secret))
	return &File{
		Version:  2,
		Name:     name,
		Secret:   obfuscateSecret(secret),
		ID:       id,
		Server:   server,
		Checksum: fmt.Sprintf("%x", sum[:8]),
	}
}

// PlainSecret returns the community secret carried by the invitation.
// Version 2 reverses the obfuscation. Version 1 returns the stored text.
func (f *File) PlainSecret() (string, error) {
	if f == nil {
		return "", fmt.Errorf("invalid invite file")
	}
	switch f.Version {
	case 1:
		return f.Secret, nil
	case 2:
		return deobfuscateSecret(f.Secret)
	default:
		return "", fmt.Errorf("invalid invite file")
	}
}

// Validate checks the version, the recovered secret, the checksum, and the
// optional server address. A version 2 identifier, when present, must be a
// canonical community id.
func (f *File) Validate() error {
	secret, err := f.PlainSecret()
	if err != nil || f.Name == "" || secret == "" {
		return fmt.Errorf("invalid invite file")
	}
	sum := sha256.Sum256([]byte(f.Name + "\x00" + secret))
	expected := fmt.Sprintf("%x", sum[:8])
	if f.Checksum != expected {
		return fmt.Errorf("invite file corrupted or tampered")
	}
	if f.Version == 2 && f.ID != "" && !protocol.ValidCommunityID(f.ID) {
		return fmt.Errorf("invalid invite file")
	}
	if strings.TrimSpace(f.Server) != "" && !validInviteServer(f.Server) {
		return fmt.Errorf("invite server refused")
	}
	return nil
}

// CommunityID returns the identifier to join. A version 2 file carries the
// frozen id. An older file, or a version 2 file without an id, derives it
// from the name and the recovered secret.
func (f *File) CommunityID() (string, error) {
	secret, err := f.PlainSecret()
	if err != nil {
		return "", err
	}
	if f.Version == 2 && protocol.ValidCommunityID(f.ID) {
		return f.ID, nil
	}
	return protocol.CommunityID(f.Name, secret), nil
}

// obfuscateSecret hides secret with the fixed pad and encodes the result.
func obfuscateSecret(secret string) string {
	return base64.StdEncoding.EncodeToString(xorPad([]byte(secret)))
}

// deobfuscateSecret reverses obfuscateSecret. Invalid base64 is refused.
func deobfuscateSecret(encoded string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) == 0 {
		return "", fmt.Errorf("invalid invite file")
	}
	return string(xorPad(raw)), nil
}

// xorPad applies the repeating invitation pad. The same function obfuscates
// and restores, because XOR is its own inverse.
func xorPad(in []byte) []byte {
	out := make([]byte, len(in))
	for i, b := range in {
		out[i] = b ^ inviteMask[i%len(inviteMask)]
	}
	return out
}

// validInviteServer accepts an http or https address with a host and no userinfo.
// A LAN or loopback host stays allowed. An empty server is checked by the caller.
func validInviteServer(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.Hostname() == "" || u.User != nil {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

// Save writes the invitation with owner-only permissions.
func Save(path string, f *File) error {
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0600)
}

// Load reads and validates one invitation file.
func Load(path string) (*File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f File
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return &f, nil
}
