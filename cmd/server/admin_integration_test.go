//go:build linux

package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAdminServerEndpointLifecycle checks loopback binding, control-file
// lifecycle, and a real authenticated ls request.
func TestAdminServerEndpointLifecycle(t *testing.T) {
	s, cid, _, _, _ := newCommunityItemFixture(t)
	dbPath := filepath.Join(t.TempDir(), "admin.db")
	ln, path, cleanup, err := startAdminServer(s, dbPath, func() {})
	if err != nil {
		t.Fatal(err)
	}
	if ln == nil {
		t.Fatal("admin listener is nil")
	}
	defer cleanup()

	info, err := readAdminInfo(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	host, _, err := net.SplitHostPort(info.Address)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		t.Fatalf("admin address = %q", info.Address)
	}
	buf, err := callAdmin(dbPath, adminRequest{Command: "ls"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(buf), cid) {
		t.Fatalf("ls response does not contain community: %s", buf)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("admin info file missing before cleanup: %v", err)
	}
	cleanup()
	_ = os.Remove(path)
}
