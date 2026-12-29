//go:build linux

package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"f2f/internal/storage"
)

// newRoleRaceFixture builds an approved community with a loaded in-memory
// state, so role tests can deliberately make that state stale.
func newRoleRaceFixture(t *testing.T) (*Server, *Community, string) {
	t.Helper()
	st, err := storage.Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	const cid = "role-race-community"
	if err := st.CreateCommunity(cid, "", ""); err != nil {
		t.Fatal(err)
	}
	s := &Server{store: st, communities: map[string]*Community{}}
	c := newCommunity("", "", nil)
	s.communities[cid] = c
	return s, c, cid
}

// presentRolePeers marks the supplied peers as currently present.
func presentRolePeers(c *Community, ids ...string) {
	now := time.Now().Unix()
	for _, id := range ids {
		c.peers[id] = &PeerInfo{PeerID: id, LastSeen: now}
	}
}

// TestTransferUsesPersistedCreator checks that a stale cached role cannot
// authorize a transfer or overwrite a role changed by another process.
func TestTransferUsesPersistedCreator(t *testing.T) {
	s, c, cid := newRoleRaceFixture(t)
	const (
		oldCreator = "aaaaaaaaaaaaaaaa"
		current    = "bbbbbbbbbbbbbbbb"
		target     = "cccccccccccccccc"
	)
	if err := s.store.SetCreator(cid, current); err != nil {
		t.Fatal(err)
	}
	c.creator = oldCreator
	presentRolePeers(c, oldCreator, current, target)

	if err := s.transferCreator(cid, oldCreator, target); err == nil {
		t.Fatal("stale cached creator authorized a transfer")
	}
	if got, err := s.store.GetCreator(cid); err != nil || got != current {
		t.Fatalf("stale transfer changed creator to %q, err=%v", got, err)
	}

	if err := s.transferCreator(cid, current, target); err != nil {
		t.Fatalf("current creator transfer failed: %v", err)
	}
	if got, err := s.store.GetCreator(cid); err != nil || got != target {
		t.Fatalf("creator after transfer = %q, err=%v", got, err)
	}
}

// TestClaimUsesPersistedCreator checks that a second claim cannot succeed
// merely because this process still has an empty cached role.
func TestClaimUsesPersistedCreator(t *testing.T) {
	s, c, cid := newRoleRaceFixture(t)
	const (
		alice = "aaaaaaaaaaaaaaaa"
		bob   = "bbbbbbbbbbbbbbbb"
	)
	presentRolePeers(c, alice, bob)
	if reply := s.botClaim(cid, alice); !strings.Contains(reply, "Tu es maintenant") {
		t.Fatalf("first claim: %q", reply)
	}
	// Simulate another process winning the role while this cache stays empty.
	c.creator = ""
	if reply := s.botClaim(cid, bob); !strings.Contains(reply, "déjà un modérateur") {
		t.Fatalf("second claim: %q", reply)
	}
	if got, err := s.store.GetCreator(cid); err != nil || got != alice {
		t.Fatalf("second claim changed creator to %q, err=%v", got, err)
	}
}

// TestModeratorPolicyUsesPersistedCreator checks that a revoked moderator is
// denied even while the in-memory community still names them.
func TestModeratorPolicyUsesPersistedCreator(t *testing.T) {
	s, c, cid := newRoleRaceFixture(t)
	const (
		oldModerator = "aaaaaaaaaaaaaaaa"
		current      = "bbbbbbbbbbbbbbbb"
	)
	if err := s.store.SetCreator(cid, current); err != nil {
		t.Fatal(err)
	}
	c.creator = oldModerator
	presentRolePeers(c, oldModerator, current)

	if reason, status := s.moderatorPolicyLocked(c, cid, oldModerator); status == 0 {
		t.Fatalf("revoked moderator was allowed: %q", reason)
	}
	if reason, status := s.moderatorPolicyLocked(c, cid, current); status != 0 {
		t.Fatalf("persisted moderator was denied: %s (%d)", reason, status)
	}
}
