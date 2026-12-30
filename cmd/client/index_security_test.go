package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestIncrementalIndexUpdatesCommunityScope ensures a paused share-scope
// change cannot leave the old community stamp in the published index.
func TestIncrementalIndexUpdatesCommunityScope(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	root := t.TempDir()
	path := filepath.Join(root, "same.txt")
	if err := os.WriteFile(path, []byte("shared"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.Communities = []CommunityConfig{{ID: "a", Name: "a"}, {ID: "b", Name: "b"}}
	c.config.SharedDirs = []SharedDir{{Path: root, Community: "a"}}
	c.reindex()
	if got := c.fileIdx["same.txt"]; got.Community != "a" {
		t.Fatalf("initial community = %q", got.Community)
	}

	// Change the scope while indexing is paused, then resume an incremental
	// pass. The unchanged metadata must not preserve the old audience.
	c.indexPaused.Store(true)
	c.config.SharedDirs = []SharedDir{{Path: root, Community: "b"}}
	c.indexPaused.Store(false)
	c.reindexIncremental()
	if got := c.fileIdx["same.txt"]; got.Community != "b" {
		t.Fatalf("scope after incremental pass = %q", got.Community)
	}
	if got := c.filesOfferedOn("a", "same", ""); len(got) != 0 {
		t.Fatalf("old community still offered the row: %+v", got)
	}
	if got := c.filesOfferedOn("b", "same", ""); len(got) != 1 {
		t.Fatalf("new community did not receive the row: %+v", got)
	}
}

// TestReindexKeepsDuplicateCommunityScope checks that configuring the same
// root for two audiences keeps one row per community. The bytes match, and
// each community still sees the file.
func TestReindexKeepsDuplicateCommunityScope(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	root := t.TempDir()
	path := filepath.Join(root, "same.txt")
	if err := os.WriteFile(path, []byte("shared"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.Communities = []CommunityConfig{{ID: "a", Name: "a"}, {ID: "b", Name: "b"}}
	c.config.SharedDirs = []SharedDir{{Path: root, Community: "a"}}
	c.reindex()
	before, ok := c.fileIdx["same.txt"]
	if !ok || before.Path != path {
		t.Fatalf("initial index = %+v", c.fileIdx)
	}
	c.config.SharedDirs = []SharedDir{{Path: root, Community: "a"}, {Path: root, Community: "b"}}
	c.reindex()
	rows := indexedRowsNamed(c.fileIdx, "same.txt")
	if len(rows) != 2 {
		t.Fatalf("community rows = %+v", c.fileIdx)
	}
	seen := map[string]bool{}
	for _, row := range rows {
		if row.Path != path || row.Hash != before.Hash {
			t.Fatalf("community row changed: %+v", row)
		}
		seen[row.Community] = true
	}
	if !seen["a"] || !seen["b"] {
		t.Fatalf("community stamps = %+v", rows)
	}
	if c.indexIncomplete {
		t.Fatal("duplicate community scope left the index incomplete")
	}
	c.reindexIncremental()
	if got := indexedRowsNamed(c.fileIdx, "same.txt"); len(got) != 2 {
		t.Fatalf("incremental community rows = %+v", c.fileIdx)
	}
	if c.indexIncomplete {
		t.Fatal("incremental duplicate community scope left the index incomplete")
	}
	if got := c.filesOfferedOn("a", "same", ""); len(got) != 1 {
		t.Fatalf("community a offer = %+v", got)
	}
	if got := c.filesOfferedOn("b", "same", ""); len(got) != 1 {
		t.Fatalf("community b offer = %+v", got)
	}
}

// TestPausedShareRemovalPurgesLocalResults checks that removing a share does
// not depend on a later index walk: stale rows and reveal handles disappear
// immediately, while an unrelated remaining share keeps its rows.
func TestPausedShareRemovalPurgesLocalResults(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	removedRoot := t.TempDir()
	keptRoot := t.TempDir()
	removedPath := filepath.Join(removedRoot, "removed.txt")
	keptPath := filepath.Join(keptRoot, "kept.txt")
	if err := os.WriteFile(removedPath, []byte("remove"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keptPath, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.SharedDirs = []SharedDir{{Path: removedRoot}, {Path: keptRoot}}
	c.reindex()
	c.searchResults["latest"] = []SearchHit{
		{Name: "removed.txt", Path: removedPath, Local: true},
		{Name: "kept.txt", Path: keptPath, Local: true},
	}
	c.indexPaused.Store(true)
	c.removeSharedDir(removedRoot, "")

	if _, ok := c.fileIdx["removed.txt"]; ok {
		t.Fatal("removed share left a cached file row")
	}
	if _, ok := c.fileIdx["kept.txt"]; !ok {
		t.Fatal("unrelated share lost its cached file row")
	}
	if len(c.searchResults["latest"]) != 1 || c.searchResults["latest"][0].Name != "kept.txt" {
		t.Fatalf("stale local search results survived: %+v", c.searchResults["latest"])
	}
	if err := c.revealLocation(removedPath); err == nil {
		t.Fatal("removed share left a usable reveal path")
	}
}
