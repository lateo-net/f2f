package storage

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"f2f/internal/protocol"
)

// TestAdminListAndDeleteCommunity checks transactional community deletion and
// cleanup of community-scoped records without touching unrelated settings.
func TestAdminListAndDeleteCommunity(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cid := protocol.CommunityID("admin-test", "a-test-secret")
	creator := strings.Repeat("b", 64)
	if err := s.CreateCommunity(cid, creator, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateCommunityItem(cid, protocol.CommunityItemPoll, creator, []byte("encrypted"), false, 2); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting("wall_post_"+cid, "mod"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting("unrelated", "keep"); err != nil {
		t.Fatal(err)
	}

	rows, err := s.ListCommunities()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != cid || rows[0].Creator != creator {
		t.Fatalf("listed communities = %+v", rows)
	}
	if err := s.DeleteCommunity(cid); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.GetCommunity(cid); !errors.Is(err, ErrCommunityNotFound) {
		t.Fatalf("community still exists: %v", err)
	}
	if items, err := s.ListCommunityItems(cid, protocol.CommunityItemPoll, false); err != nil || len(items) != 0 {
		t.Fatalf("items remain after delete: %+v, %v", items, err)
	}
	if value, err := s.GetSettingE("wall_post_"+cid, ""); err != nil || value != "" {
		t.Fatalf("community setting remains: %q, %v", value, err)
	}
	if value, err := s.GetSettingE("unrelated", ""); err != nil || value != "keep" {
		t.Fatalf("unrelated setting changed: %q, %v", value, err)
	}
	if err := s.DeleteCommunity(cid); !errors.Is(err, ErrCommunityNotFound) {
		t.Fatalf("second delete error = %v", err)
	}
}
