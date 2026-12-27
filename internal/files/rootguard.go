package files

import (
	"errors"
	"os"
)

// RootGuard pins the identity of a configured directory across a walk. Each
// file operation reopens the root and compares it with the captured identity,
// so replacing the configured path with another real directory fails closed.
type RootGuard struct {
	root     string
	identity os.FileInfo
}

// rootIdentity returns metadata from a securely opened root descriptor.
func rootIdentity(root string) (os.FileInfo, error) {
	handle, err := openRootSecure(root)
	if err != nil {
		return nil, err
	}
	info, statErr := handle.Stat(".")
	closeErr := handle.Close()
	if statErr != nil {
		return nil, statErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return info, nil
}

// NewRootGuard captures the identity of root for subsequent file operations.
func NewRootGuard(root string) (*RootGuard, error) {
	identity, err := rootIdentity(root)
	if err != nil {
		return nil, err
	}
	return &RootGuard{root: root, identity: identity}, nil
}

// Validate checks that root still resolves to the captured directory. It is
// called after a walk as well as before each file operation.
func (g *RootGuard) Validate() error {
	if g == nil {
		return errors.New("nil root guard")
	}
	current, err := rootIdentity(g.root)
	if err != nil {
		return err
	}
	if !os.SameFile(g.identity, current) {
		return errUnsafePath
	}
	return nil
}

// RegularFileInfo verifies one file without changing the captured root identity.
func (g *RootGuard) RegularFileInfo(name string) (os.FileInfo, error) {
	if g == nil {
		return nil, errors.New("nil root guard")
	}
	return regularFileInfoChecked(g.root, name, g.identity)
}

// HashRegular hashes one file and rechecks both the file and root identity.
func (g *RootGuard) HashRegular(name string) (string, os.FileInfo, error) {
	if g == nil {
		return "", nil, errors.New("nil root guard")
	}
	return hashRegularChecked(g.root, name, g.identity)
}
