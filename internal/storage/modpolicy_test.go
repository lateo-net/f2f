package storage

import (
	"path/filepath"
	"testing"
)

// TestModPolicyReadsOneConsistentSnapshot checks that a second store sees a
// complete level/prompt pair rather than a mixture of two updates.
func TestModPolicyReadsOneConsistentSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f2f.db")
	first, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err := first.SetSetting("mod_prompt", "administrator rule"); err != nil {
		t.Fatal(err)
	}
	if err := first.SetCommunityModPolicy("cid", "ban", "first rule"); err != nil {
		t.Fatal(err)
	}
	level, prompt, admin, err := second.GetModPolicy("cid", "default rule")
	if err != nil || level != "ban" || prompt != "first rule" || admin != "administrator rule" {
		t.Fatalf("policy = %q, %q, %q, %v", level, prompt, admin, err)
	}
	if err := second.SetCommunityModPolicy("cid", "silence", "second rule"); err != nil {
		t.Fatal(err)
	}
	level, prompt, admin, err = first.GetModPolicy("cid", "default rule")
	if err != nil || level != "silence" || prompt != "second rule" || admin != "administrator rule" {
		t.Fatalf("updated policy = %q, %q, %q, %v", level, prompt, admin, err)
	}
}

// TestModPolicyDefaults checks that missing rows retain the caller's defaults.
func TestModPolicyDefaults(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	level, prompt, admin, err := s.GetModPolicy("missing", "default rule")
	if err != nil || level != "off" || prompt != "" || admin != "default rule" {
		t.Fatalf("defaults = %q, %q, %q, %v", level, prompt, admin, err)
	}
}
