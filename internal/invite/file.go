package invite

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/bits"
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

// inviteSeed is the fixed material mixed into the version 3 keystream.
// It is not a key. Anyone with the client can reverse the masking.
// The seed length is a multiple of 8.
var inviteSeed = []byte("f2f-invite-obfuscation-v3-seed!!")

// maxInviteField caps one decoded invitation field. The import body is
// already bounded, and this keeps a crafted field from growing without limit.
const maxInviteField = 4096

// File is a portable invitation that can be sent to a friend.
// It contains the minimum data needed to join a community.
// In memory, every field is plaintext. Version 1 stores those fields in
// cleartext. Version 2 stores an obfuscated secret. Version 3 obfuscates
// every field except the version number. Older versions stay importable.
type File struct {
	Version  int    `json:"v"`
	Name     string `json:"name"`
	Secret   string `json:"secret"`
	ID       string `json:"id,omitempty"`
	Server   string `json:"server,omitempty"`
	Checksum string `json:"checksum"` // sha256 of name||secret to detect corruption
}

// wireFile is the JSON shape written to disk. It has no methods, so encoding
// it does not recurse into File's marshaler.
type wireFile struct {
	Version  int    `json:"v"`
	Name     string `json:"name"`
	Secret   string `json:"secret"`
	ID       string `json:"id,omitempty"`
	Server   string `json:"server,omitempty"`
	Checksum string `json:"checksum"`
}

// New builds a version 3 invitation. id is the frozen community identifier.
// An empty id is derived from name and secret, which is correct only before
// the first secret rotation. The returned fields stay in plaintext; writing
// the file obfuscates them.
func New(name, secret, server, id string) *File {
	if id == "" {
		id = protocol.CommunityID(name, secret)
	}
	sum := sha256.Sum256([]byte(name + "\x00" + secret))
	return &File{
		Version:  3,
		Name:     name,
		Secret:   secret,
		ID:       id,
		Server:   server,
		Checksum: fmt.Sprintf("%x", sum[:8]),
	}
}

// MarshalJSON writes a version 3 invitation with every field except the
// version number obfuscated. The masking is reversible and is not encryption.
func (f File) MarshalJSON() ([]byte, error) {
	return json.Marshal(wireFile{
		Version:  3,
		Name:     obfuscateField("name", f.Name),
		Secret:   obfuscateField("secret", f.Secret),
		ID:       obfuscateField("id", f.ID),
		Server:   obfuscateField("server", f.Server),
		Checksum: obfuscateField("checksum", f.Checksum),
	})
}

// UnmarshalJSON reads versions 1, 2, and 3 and stores plaintext fields.
// Version 1 is cleartext. Version 2 reverses the secret pad. Version 3
// reverses the field masking.
func (f *File) UnmarshalJSON(data []byte) error {
	var raw wireFile
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	switch raw.Version {
	case 1:
		*f = File(raw)
		return nil
	case 2:
		secret, err := deobfuscateSecret(raw.Secret)
		if err != nil {
			return err
		}
		*f = File{
			Version:  2,
			Name:     raw.Name,
			Secret:   secret,
			ID:       raw.ID,
			Server:   raw.Server,
			Checksum: raw.Checksum,
		}
		return nil
	case 3:
		name, err := deobfuscateField("name", raw.Name)
		if err != nil {
			return err
		}
		secret, err := deobfuscateField("secret", raw.Secret)
		if err != nil {
			return err
		}
		id, err := deobfuscateField("id", raw.ID)
		if err != nil {
			return err
		}
		server, err := deobfuscateField("server", raw.Server)
		if err != nil {
			return err
		}
		checksum, err := deobfuscateField("checksum", raw.Checksum)
		if err != nil {
			return err
		}
		*f = File{
			Version:  3,
			Name:     name,
			Secret:   secret,
			ID:       id,
			Server:   server,
			Checksum: checksum,
		}
		return nil
	default:
		*f = File{Version: raw.Version}
		return nil
	}
}

// PlainSecret returns the community secret carried by the invitation.
// After a successful read, the secret is already plaintext.
func (f *File) PlainSecret() (string, error) {
	if f == nil {
		return "", fmt.Errorf("invalid invite file")
	}
	switch f.Version {
	case 1, 2, 3:
		return f.Secret, nil
	default:
		return "", fmt.Errorf("invalid invite file")
	}
}

// Validate checks the version, the recovered secret, the checksum, and the
// optional server address. A version 2 or 3 identifier, when present, must
// be a canonical community id.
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
	if (f.Version == 2 || f.Version == 3) && f.ID != "" && !protocol.ValidCommunityID(f.ID) {
		return fmt.Errorf("invalid invite file")
	}
	if strings.TrimSpace(f.Server) != "" && !validInviteServer(f.Server) {
		return fmt.Errorf("invite server refused")
	}
	return nil
}

// CommunityID returns the identifier to join. A version 2 or 3 file carries
// the frozen id. An older file, or a file without an id, derives it from the
// name and the recovered secret.
func (f *File) CommunityID() (string, error) {
	secret, err := f.PlainSecret()
	if err != nil {
		return "", err
	}
	if (f.Version == 2 || f.Version == 3) && protocol.ValidCommunityID(f.ID) {
		return f.ID, nil
	}
	return protocol.CommunityID(f.Name, secret), nil
}

// obfuscateSecret hides secret with the version 2 pad and encodes the result.
// It remains available so tests can build a legacy version 2 file.
func obfuscateSecret(secret string) string {
	return base64.StdEncoding.EncodeToString(xorPad([]byte(secret)))
}

// deobfuscateSecret reverses the version 2 secret pad. Invalid base64 is refused.
func deobfuscateSecret(encoded string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) == 0 || len(raw) > maxInviteField {
		return "", fmt.Errorf("invalid invite file")
	}
	return string(xorPad(raw)), nil
}

// xorPad applies the repeating version 2 pad. The same function obfuscates
// and restores, because XOR is its own inverse.
func xorPad(in []byte) []byte {
	out := make([]byte, len(in))
	for i, b := range in {
		out[i] = b ^ inviteMask[i%len(inviteMask)]
	}
	return out
}

// obfuscateField hides one version 3 field and encodes the result.
// An empty field stays empty so an omitted server is not invented.
func obfuscateField(label, plain string) string {
	if plain == "" {
		return ""
	}
	return base64.StdEncoding.EncodeToString(mixField(label, []byte(plain)))
}

// deobfuscateField reverses obfuscateField. Invalid base64 is refused.
func deobfuscateField(label, encoded string) (string, error) {
	if encoded == "" {
		return "", nil
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) == 0 || len(raw) > maxInviteField {
		return "", fmt.Errorf("invalid invite file")
	}
	return string(unmixField(label, raw)), nil
}

// mixField applies the version 3 masking: a field-specific keystream, a
// position-dependent rotation and offset, then a byte reversal.
func mixField(label string, in []byte) []byte {
	stream := inviteKeystream(label, len(in))
	salt := inviteFieldSalt(label)
	out := make([]byte, len(in))
	for i, b := range in {
		x := b ^ stream[i]
		x = bits.RotateLeft8(x, inviteRotate(i))
		x += salt + byte(i)
		out[i] = x
	}
	reverseBytes(out)
	return out
}

// unmixField reverses mixField.
func unmixField(label string, in []byte) []byte {
	raw := append([]byte(nil), in...)
	reverseBytes(raw)
	stream := inviteKeystream(label, len(raw))
	salt := inviteFieldSalt(label)
	out := make([]byte, len(raw))
	for i, b := range raw {
		x := b - salt - byte(i)
		x = bits.RotateLeft8(x, -inviteRotate(i))
		out[i] = x ^ stream[i]
	}
	return out
}

// inviteRotate returns a left rotation between 1 and 7 for byte position i.
// A rotation of 0 or 8 bits would leave the byte unchanged.
func inviteRotate(i int) int {
	return i%7 + 1
}

// inviteKeystream builds len bytes from SHA-256 in counter mode.
// The label separates fields so the same text does not encode the same way.
func inviteKeystream(label string, n int) []byte {
	out := make([]byte, 0, n)
	var counter uint64
	var block [8]byte
	for len(out) < n {
		sum := sha256.New()
		sum.Write(inviteSeed)
		sum.Write([]byte{0})
		sum.Write([]byte(label))
		binary.BigEndian.PutUint64(block[:], counter)
		sum.Write(block[:])
		out = append(out, sum.Sum(nil)...)
		counter++
	}
	return out[:n]
}

// inviteFieldSalt returns one byte derived from the field label.
func inviteFieldSalt(label string) byte {
	sum := sha256.Sum256(append(append([]byte{}, inviteSeed...), label...))
	return sum[0]
}

// reverseBytes reverses b in place.
func reverseBytes(b []byte) {
	for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
		b[i], b[j] = b[j], b[i]
	}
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
