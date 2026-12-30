package storage

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"f2f/internal/protocol"
)

// TestSetCreatorRequiresAnApprovedCommunity checks that a role update cannot
// double as community creation and that an approved row can still be updated.
func TestSetCreatorRequiresAnApprovedCommunity(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SetCreator("missing", "alice"); !errors.Is(err, ErrCommunityNotFound) {
		t.Fatalf("missing community error = %v", err)
	}
	if err := s.CreateCommunity("cid", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCreator("cid", "alice"); err != nil {
		t.Fatal(err)
	}
	creator, err := s.GetCreator("cid")
	if err != nil || creator != "alice" {
		t.Fatalf("creator = %q, err = %v", creator, err)
	}
}

// TestSetCreatorExpectedRejectsStaleRole checks that a conditional update
// cannot transfer or claim a role after the persisted creator has changed.
func TestSetCreatorExpectedRejectsStaleRole(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateCommunity("cid", "alice", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCreatorExpected("cid", "mallory", "bob"); !errors.Is(err, ErrCommunityCreatorChanged) {
		t.Fatalf("stale transfer error = %v", err)
	}
	if err := s.SetCreatorExpected("cid", "alice", "bob"); err != nil {
		t.Fatalf("current transfer: %v", err)
	}
	if err := s.SetCreatorExpected("cid", "alice", "carol"); !errors.Is(err, ErrCommunityCreatorChanged) {
		t.Fatalf("stale second transfer error = %v", err)
	}
	creator, err := s.GetCreator("cid")
	if err != nil || creator != "bob" {
		t.Fatalf("creator after stale updates = %q, err=%v", creator, err)
	}
}

// TestMigrateCommunityPublicKeyRequiresPersistedCreator checks that only the
// persisted creator can install the legacy public key.
func TestMigrateCommunityPublicKeyRequiresPersistedCreator(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateCommunity("cid", "alice", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.MigrateCommunityPublicKey("cid", "mallory", "new-key"); !errors.Is(err, ErrCommunityCreatorChanged) {
		t.Fatalf("wrong creator error = %v", err)
	}
	_, key, err := s.GetCommunity("cid")
	if err != nil || key != "" {
		t.Fatalf("wrong creator changed key = %q, err = %v", key, err)
	}
	if err := s.MigrateCommunityPublicKey("cid", "alice", "new-key"); err != nil {
		t.Fatal(err)
	}
	_, key, err = s.GetCommunity("cid")
	if err != nil || key != "new-key" {
		t.Fatalf("creator key = %q, err = %v", key, err)
	}
}

// TestLeavePeerRollsBackRoleAndIndexTogether checks that a failed index delete
// also rolls back the creator update in the same transaction.
func TestLeavePeerRollsBackRoleAndIndexTogether(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateCommunity("cid", "alice", ""); err != nil {
		t.Fatal(err)
	}
	if accepted, err := s.PutFileIndex("cid", "alice", []byte("index"), 4); err != nil || !accepted {
		t.Fatalf("put index: accepted=%v err=%v", accepted, err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER reject_index_delete BEFORE DELETE ON file_indexes
		BEGIN SELECT RAISE(ABORT, 'reject delete'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.LeavePeer("cid", "alice", "alice"); err == nil {
		t.Fatal("delete unexpectedly succeeded")
	}
	creator, err := s.GetCreator("cid")
	if err != nil || creator != "alice" {
		t.Fatalf("creator after rollback = %q, err = %v", creator, err)
	}
	blob, err := s.FileIndex("cid", "alice")
	if err != nil || string(blob) != "index" {
		t.Fatalf("index after rollback = %q, err = %v", blob, err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER reject_index_delete`); err != nil {
		t.Fatal(err)
	}
	if err := s.LeavePeer("cid", "alice", "alice"); err != nil {
		t.Fatal(err)
	}
	creator, err = s.GetCreator("cid")
	if err != nil || creator != "" {
		t.Fatalf("creator after leave = %q, err = %v", creator, err)
	}
}

// TestTemplateRelatedRowsRequireStoredTheme checks that history, reports, and
// previews cannot be inserted for an id after its theme has been deleted.
func TestTemplateRelatedRowsRequireStoredTheme(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const id = "abcd1234abcd1234"
	if err := s.NoteTemplateUpload("Gunnm", id, "add", 10); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("history error = %v", err)
	}
	if err := s.NoteTemplateReport(id, "abcdabcdabcdabcd", 20); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("report error = %v", err)
	}
	if err := s.SaveTemplatePreview(id, TemplatePreview{Color: "#fff"}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("preview error = %v", err)
	}
	for _, table := range []string{"template_history", "template_reports", "template_previews"} {
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM `+table+` WHERE template_id = ?`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("%s contains %d orphan rows", table, n)
		}
	}
}

// TestRotateCommunitySecretHonorsPeriod checks that a rotation is refused
// before 32 days and that a later rotation keeps the previous public key.
func TestRotateCommunitySecretHonorsPeriod(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateCommunity("cid", "alice", "key-1"); err != nil {
		t.Fatal(err)
	}
	now := int64(1_800_000_000)
	if err := s.RotateCommunitySecret("cid", "alice", "key-1", "key-2", 0, []byte("blob-one"), now); !errors.Is(err, ErrCommunityRotateTooSoon) {
		t.Fatalf("early rotation error = %v", err)
	}
	period := int64(protocol.SecretRotatePeriod.Seconds())
	if _, err := s.db.Exec(`UPDATE communities SET created_at = ? WHERE id = ?`, now-period, "cid"); err != nil {
		t.Fatal(err)
	}
	if err := s.RotateCommunitySecret("cid", "alice", "key-1", "key-2", 0, []byte("blob-one"), now); err != nil {
		t.Fatal(err)
	}
	st, err := s.GetCommunityRotation("cid")
	if err != nil {
		t.Fatal(err)
	}
	if st.PublicKey != "key-2" || st.PreviousKey != "key-1" || st.Generation != 1 || string(st.RekeyBlob) != "blob-one" {
		t.Fatalf("rotation state = %+v", st)
	}
	if err := s.RotateCommunitySecret("cid", "alice", "key-2", "key-3", 1, []byte("blob-two"), now+period-1); !errors.Is(err, ErrCommunityRotateTooSoon) {
		t.Fatalf("second early rotation error = %v", err)
	}
}
