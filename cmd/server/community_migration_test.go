//go:build linux

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/storage"
)

// migrationFixture creates an approved community with the requested public key.
func migrationFixture(t *testing.T, creator string, publicKey string) (*Server, string, *storage.Store) {
	t.Helper()
	st, err := storage.Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cid := protocol.CommunityID("migration-test", "legacy-secret")
	if err := st.CreateCommunity(cid, creator, publicKey); err != nil {
		t.Fatal(err)
	}
	return &Server{store: st, communities: map[string]*Community{}, lockouts: map[string]*lockout{}}, cid, st
}

// migrationRequest signs and sends one creator migration request.
func migrationRequest(s *Server, cid string, id *protocol.PeerIdentity, replacement *protocol.CommunityKey) *httptest.ResponseRecorder {
	canonicalKey := base64.StdEncoding.EncodeToString(replacement.PublicKey)
	ts := time.Now().Unix()
	sig := id.Sign(cid, id.ID, ts, []byte("migrate|"+canonicalKey))
	body, _ := json.Marshal(map[string]any{
		"community_id":         cid,
		"community_public_key": canonicalKey,
		"peer_id":              id.ID,
		"timestamp":            ts,
		"signature":            base64.StdEncoding.EncodeToString(sig),
		"public_key":           base64.StdEncoding.EncodeToString(id.PublicKey),
	})
	rec := httptest.NewRecorder()
	s.handleMigrateCommunity(rec, httptest.NewRequest(http.MethodPost, "/v1/community/migrate", bytes.NewReader(body)))
	return rec
}

// TestCommunityMigrationIsLegacyCreatorOnly checks the migration boundary.
func TestRejectedMigrationDoesNotPublishCommunity(t *testing.T) {
	creator, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	other, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	s, cid, _ := migrationFixture(t, creator.ID, "")
	replacement, err := protocol.DeriveCommunityKey(cid, "replacement-secret")
	if err != nil {
		t.Fatal(err)
	}
	if rec := migrationRequest(s, cid, other, replacement); rec.Code != http.StatusForbidden {
		t.Fatalf("non-creator migration: %d %s", rec.Code, rec.Body.String())
	}
	if s.existingCommunity(cid) != nil {
		t.Fatal("a rejected migration published the community")
	}
}

func TestRejectedTransferDoesNotPublishCommunity(t *testing.T) {
	creator, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	target, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	s, cid, _ := migrationFixture(t, creator.ID, "")
	if err := s.transferCreator(cid, creator.ID, target.ID); err == nil {
		t.Fatal("transfer without a current community unexpectedly succeeded")
	}
	if s.existingCommunity(cid) != nil {
		t.Fatal("a rejected transfer published the community")
	}
}

func TestCommunityMigrationIsLegacyCreatorOnly(t *testing.T) {
	creator, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	other, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := protocol.DeriveCommunityKey(protocol.CommunityID("migration-test", "legacy-secret"), "replacement-secret")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("creator migrates a legacy key", func(t *testing.T) {
		s, cid, st := migrationFixture(t, creator.ID, "")
		if rec := migrationRequest(s, cid, creator, replacement); rec.Code != http.StatusNoContent {
			t.Fatalf("migration: %d %s", rec.Code, rec.Body.String())
		}
		_, publicKey, err := st.GetCommunity(cid)
		if err != nil {
			t.Fatal(err)
		}
		if publicKey != base64.StdEncoding.EncodeToString(replacement.PublicKey) {
			t.Fatalf("stored public key was not rotated: %q", publicKey)
		}
	})

	t.Run("another peer cannot migrate", func(t *testing.T) {
		s, cid, st := migrationFixture(t, creator.ID, "")
		if rec := migrationRequest(s, cid, other, replacement); rec.Code != http.StatusForbidden {
			t.Fatalf("non-creator migration: %d %s", rec.Code, rec.Body.String())
		}
		_, publicKey, err := st.GetCommunity(cid)
		if err != nil {
			t.Fatal(err)
		}
		if publicKey != "" {
			t.Fatalf("non-creator changed the key: %q", publicKey)
		}
	})

	t.Run("an existing key cannot be rotated", func(t *testing.T) {
		oldKey := base64.StdEncoding.EncodeToString(replacement.PublicKey)
		s, cid, st := migrationFixture(t, creator.ID, oldKey)
		secondReplacement, err := protocol.DeriveCommunityKey(cid, "second-replacement")
		if err != nil {
			t.Fatal(err)
		}
		if rec := migrationRequest(s, cid, creator, secondReplacement); rec.Code != http.StatusConflict {
			t.Fatalf("second migration: %d %s", rec.Code, rec.Body.String())
		}
		_, publicKey, err := st.GetCommunity(cid)
		if err != nil {
			t.Fatal(err)
		}
		if publicKey != oldKey {
			t.Fatalf("existing key was replaced: %q", publicKey)
		}
	})

	t.Run("a repeated creator request cannot rotate the new key", func(t *testing.T) {
		s, cid, st := migrationFixture(t, creator.ID, "")
		if rec := migrationRequest(s, cid, creator, replacement); rec.Code != http.StatusNoContent {
			t.Fatalf("first migration: %d %s", rec.Code, rec.Body.String())
		}
		secondReplacement, err := protocol.DeriveCommunityKey(cid, "second-replacement")
		if err != nil {
			t.Fatal(err)
		}
		if rec := migrationRequest(s, cid, creator, secondReplacement); rec.Code != http.StatusConflict {
			t.Fatalf("repeated migration: %d %s", rec.Code, rec.Body.String())
		}
		_, publicKey, err := st.GetCommunity(cid)
		if err != nil {
			t.Fatal(err)
		}
		if want := base64.StdEncoding.EncodeToString(replacement.PublicKey); publicKey != want {
			t.Fatalf("repeated migration replaced the key: %q", publicKey)
		}
	})
}
