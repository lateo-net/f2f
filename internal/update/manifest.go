package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	MaxManifestBytes = 16 << 10
	MaxBinaryBytes   = 64 << 20
	maxCommitRunes   = 40
	maxDateRunes     = 10
)

// File is one published binary and its digest.
type File struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Manifest is the signed release description for unstable or stable.
// Seq is a monotonic counter, the Unix time of signing. A client that already
// accepted a higher seq refuses this manifest, so an old signed release cannot
// be replayed as an update.
type Manifest struct {
	Channel string          `json:"channel"`
	Commit  string          `json:"commit"`
	Date    string          `json:"date"`
	Seq     int64           `json:"seq"`
	Files   map[string]File `json:"files"`
}

// ParseManifest reads and checks a manifest body. The channel must match want.
func ParseManifest(body []byte, wantChannel string) (Manifest, error) {
	if len(body) == 0 || len(body) > MaxManifestBytes {
		return Manifest{}, fmt.Errorf("manifeste trop grand")
	}
	var m Manifest
	if err := json.Unmarshal(body, &m); err != nil {
		return Manifest{}, fmt.Errorf("manifeste illisible")
	}
	if m.Channel != wantChannel || (m.Channel != ChannelStable && m.Channel != ChannelUnstable) {
		return Manifest{}, fmt.Errorf("canal du manifeste refusé")
	}
	m.Commit = strings.ToLower(strings.TrimSpace(m.Commit))
	if !isCommit(m.Commit) {
		return Manifest{}, fmt.Errorf("commit du manifeste refusé")
	}
	if utf8.RuneCountInString(m.Date) != maxDateRunes {
		return Manifest{}, fmt.Errorf("date du manifeste refusée")
	}
	if m.Seq <= 0 {
		return Manifest{}, fmt.Errorf("séquence du manifeste refusée")
	}
	if len(m.Files) == 0 || len(m.Files) > 16 {
		return Manifest{}, fmt.Errorf("fichiers du manifeste refusés")
	}
	for name, file := range m.Files {
		if !validFileName(name) || !isSHA256(file.SHA256) || file.Size <= 0 || file.Size > MaxBinaryBytes {
			return Manifest{}, fmt.Errorf("fichier du manifeste refusé")
		}
	}
	return m, nil
}

// VerifyManifest checks the Ed25519 signature over the exact manifest bytes.
func VerifyManifest(body, sig []byte, pub ed25519.PublicKey) error {
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("clé de release absente")
	}
	if len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("signature du manifeste refusée")
	}
	if !ed25519.Verify(pub, body, sig) {
		return fmt.Errorf("signature du manifeste refusée")
	}
	return nil
}

// EmbeddedPublicKey returns the compiled release key.
func EmbeddedPublicKey() (ed25519.PublicKey, error) {
	raw, err := hex.DecodeString(PublicKeyHex)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("clé de release absente")
	}
	return ed25519.PublicKey(raw), nil
}

// FileDigest returns the lowercase hex SHA-256 of body.
func FileDigest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// ClientFile is the published client name for this platform.
// The name stays flat so a forge release asset can carry it.
func ClientFile(goos, goarch string) string {
	name := "f2f-client-" + goos + "-" + goarch
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

// ServerFile is the published Linux server name for this platform.
// FreeBSD and Windows are outside this update path: the server is intended for Linux.
func ServerFile(goos, goarch string) (string, error) {
	if goos != "linux" {
		return "", fmt.Errorf("mise à jour du serveur indisponible sur cette plateforme")
	}
	switch goarch {
	case "amd64", "arm64":
	default:
		return "", fmt.Errorf("mise à jour du serveur indisponible sur cette plateforme")
	}
	return "f2f-server-" + goos + "-" + goarch, nil
}

func isCommit(s string) bool {
	if len(s) < 7 || len(s) > maxCommitRunes {
		return false
	}
	for _, r := range s {
		if r < '0' || (r > '9' && r < 'a') || r > 'f' {
			return false
		}
	}
	return true
}

func isSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		if r < '0' || (r > '9' && r < 'a') || r > 'f' {
			return false
		}
	}
	return true
}

func validFileName(name string) bool {
	if name == "" || strings.Contains(name, "..") || strings.HasPrefix(name, "/") {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}
