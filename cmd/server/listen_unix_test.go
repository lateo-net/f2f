//go:build linux

package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

// TestUnixListenIsPrivateAndReplacesAStaleSocket checks the shared-hosting
// socket: mode 0600, a second process cannot bind it, and a dead socket file
// does not block the next start. A regular file at the same path is refused.
func TestUnixListenIsPrivateAndReplacesAStaleSocket(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f2f.sock")
	ln, err := listenAddr("unix:" + path)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", fi.Mode().Perm())
	}
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if _, err := listenAddr("unix:" + path); err == nil {
		t.Fatal("expected the live socket to be busy")
	}
	ln.Close()
	ln2, err := listenAddr("unix:" + path)
	if err != nil {
		t.Fatal(err)
	}
	ln2.Close()

	blocked := filepath.Join(dir, "not-a-socket")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := listenAddr("unix:" + blocked); err == nil {
		t.Fatal("expected a regular file to be rejected")
	}
}

// TestUnixListenKeepsASocketItCannotProbe checks that a dial failure other
// than connection refused does not delete a socket another process may own.
func TestUnixListenKeepsASocketItCannotProbe(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f2f.sock")
	ln, err := listenAddr("unix:" + path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := listenAddr("unix:" + path); err == nil {
		t.Fatal("expected an unreadable live socket to be refused")
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("live socket was removed: %v", err)
	}
}
