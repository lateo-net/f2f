package invite

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// File is a portable invitation that can be sent to a friend.
// It contains the minimum data needed to join a community.
// The secret is stored in cleartext inside the file — treat the file as sensitive.
type File struct {
	Version  int    `json:"v"`
	Name     string `json:"name"`
	Secret   string `json:"secret"`
	Server   string `json:"server,omitempty"`
	Checksum string `json:"checksum"` // sha256 of name||secret to detect corruption
}

func New(name, secret, server string) *File {
	sum := sha256.Sum256([]byte(name + "\x00" + secret))
	return &File{
		Version:  1,
		Name:     name,
		Secret:   secret,
		Server:   server,
		Checksum: fmt.Sprintf("%x", sum[:8]), // short checksum
	}
}

func (f *File) Validate() error {
	if f.Version != 1 || f.Name == "" || f.Secret == "" {
		return fmt.Errorf("invalid invite file")
	}
	sum := sha256.Sum256([]byte(f.Name + "\x00" + f.Secret))
	expected := fmt.Sprintf("%x", sum[:8])
	if f.Checksum != expected {
		return fmt.Errorf("invite file corrupted or tampered")
	}
	if strings.TrimSpace(f.Server) != "" && !validInviteServer(f.Server) {
		return fmt.Errorf("invite server refused")
	}
	return nil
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

func Save(path string, f *File) error {
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0600)
}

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
