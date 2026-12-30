package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"f2f/internal/files"
)

// TestShareStampChangedIgnoresAnUnchangedFile checks that a matching size
// and date does not ask for an index, and that a new, edited, or removed
// file does. The file bytes are not part of the comparison.
func TestShareStampChangedIgnoresAnUnchangedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(path, []byte("aa"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	indexed := map[string]fileStamp{
		filepath.Clean(path): {size: info.Size(), mtime: info.ModTime().Unix()},
	}
	changed, err := shareStampChanged(dir, indexed, nil, nil, nil)
	if err != nil || changed {
		t.Fatalf("unchanged changed=%v err=%v", changed, err)
	}
	if err := os.WriteFile(path, []byte("bbb"), 0600); err != nil {
		t.Fatal(err)
	}
	// A same-second rewrite can keep the old modification time. Push it back
	// so the date is the signal, which is what the check is allowed to use.
	past := time.Now().Add(-2 * time.Second)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
	changed, err = shareStampChanged(dir, indexed, nil, nil, nil)
	if err != nil || !changed {
		t.Fatalf("edited changed=%v err=%v", changed, err)
	}
	fresh, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	indexed[filepath.Clean(path)] = fileStamp{size: fresh.Size(), mtime: fresh.ModTime().Unix()}
	extra := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(extra, []byte("b"), 0600); err != nil {
		t.Fatal(err)
	}
	changed, err = shareStampChanged(dir, indexed, nil, nil, nil)
	if err != nil || !changed {
		t.Fatalf("new file changed=%v err=%v", changed, err)
	}
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	indexed[filepath.Join(dir, "gone.txt")] = fileStamp{size: 1, mtime: 1}
	changed, err = shareStampChanged(dir, indexed, nil, nil, nil)
	if err != nil || !changed {
		t.Fatalf("removed file changed=%v err=%v", changed, err)
	}
}

// TestShareStampChangedLeavesOtherTrees checks that a file outside the share
// does not force a pass, and that a pause does not either.
func TestShareStampChangedLeavesOtherTrees(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(path, []byte("a"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	indexed := map[string]fileStamp{
		filepath.Clean(path):          {size: info.Size(), mtime: info.ModTime().Unix()},
		filepath.Join(dir, "..", "z"): {size: 1, mtime: 1},
	}
	changed, err := shareStampChanged(dir, indexed, nil, nil, nil)
	if err != nil || changed {
		t.Fatalf("outside file changed=%v err=%v", changed, err)
	}
	changed, err = shareStampChanged(dir, indexed, nil, nil, func() bool { return true })
	if err != nil || changed {
		t.Fatalf("paused changed=%v err=%v", changed, err)
	}
}

// TestMaybeReindexSkipsWhenAnIndexIsRunning checks that a periodic check
// does not start a second pass while one is already marked running.
func TestMaybeReindexSkipsWhenAnIndexIsRunning(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.SharedDirs = []SharedDir{{Path: dir}}
	c.indexJobs = 1
	c.maybeReindexShared()
	if len(c.fileIdx) != 0 {
		t.Fatalf("index started while busy: %d", len(c.fileIdx))
	}
}

// TestIndexPollIntervalIsSixteenMinutes locks the cadence preserved in the code.
func TestIndexPollIntervalIsSixteenMinutes(t *testing.T) {
	if indexPollInterval != 16*time.Minute || indexPollInterval%(16*time.Second) != 0 {
		t.Fatalf("poll %s", indexPollInterval)
	}
}

func TestIncrementalIndexKeepsPreviousIndexOnFailure(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	root := t.TempDir()
	path := filepath.Join(root, "visible.txt")
	if err := os.WriteFile(path, []byte("shared"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.SharedDirs = []SharedDir{{Path: root}}
	c.reindex()
	before, ok := c.fileIdx["visible.txt"]
	if !ok || before.Path != path {
		t.Fatalf("initial index = %+v", c.fileIdx)
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	c.reindexIncremental()
	after, ok := c.fileIdx["visible.txt"]
	if !ok || after.Path != before.Path || after.Hash != before.Hash {
		t.Fatalf("failed pass replaced the previous index: before=%+v after=%+v", before, after)
	}
}

// TestIncrementalIndexPauseKeepsPreviousSnapshot checks that a pause during a
// walk cannot commit the files already visited or make the partial snapshot
// publishable. The first file is changed so the old implementation would
// visibly replace its row before stopping at the second file.
func TestIncrementalIndexPauseKeepsPreviousSnapshot(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	root := t.TempDir()
	first := filepath.Join(root, "a.txt")
	second := filepath.Join(root, "b.txt")
	if err := os.WriteFile(first, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.SharedDirs = []SharedDir{{Path: root}}
	c.reindex()
	beforeFirst := c.fileIdx["a.txt"]
	beforeSecond := c.fileIdx["b.txt"]
	if beforeFirst.Path == "" || beforeSecond.Path == "" || c.indexIncomplete {
		t.Fatalf("initial index is not complete: %+v", c.fileIdx)
	}
	if err := os.WriteFile(first, []byte("changed contents"), 0o600); err != nil {
		t.Fatal(err)
	}

	// The injected check is called once before the pass, once for the share,
	// then for the root and each file. Stop at b.txt, after a.txt was hashed.
	calls := 0
	c.reindexIncrementalWithStop(func() bool {
		calls++
		return calls > 4
	})
	if calls < 5 {
		t.Fatalf("pause was not reached during the walk: %d checks", calls)
	}
	c.mu.RLock()
	afterFirst := c.fileIdx["a.txt"]
	afterSecond := c.fileIdx["b.txt"]
	incomplete := c.indexIncomplete
	c.mu.RUnlock()
	if afterFirst.Hash != beforeFirst.Hash || afterFirst.Size != beforeFirst.Size || afterFirst.Mtime != beforeFirst.Mtime {
		t.Fatalf("paused pass replaced the first row: before=%+v after=%+v", beforeFirst, afterFirst)
	}
	if afterSecond.Hash != beforeSecond.Hash || afterSecond.Size != beforeSecond.Size || afterSecond.Mtime != beforeSecond.Mtime {
		t.Fatalf("paused pass replaced the second row: before=%+v after=%+v", beforeSecond, afterSecond)
	}
	if !incomplete {
		t.Fatal("paused pass was marked complete")
	}
}

// indexedRowsNamed returns every index row stored under name.
func indexedRowsNamed(idx map[string]files.FileMeta, name string) []files.FileMeta {
	var out []files.FileMeta
	for _, meta := range idx {
		if meta.Name == name {
			out = append(out, meta)
		}
	}
	return out
}

// TestReindexKeepsDifferentHashesOfOneRelativeName checks that the same
// relative name with two hashes stays as two rows, and that the later
// share's other files are still indexed.
func TestReindexKeepsDifferentHashesOfOneRelativeName(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	first := t.TempDir()
	second := t.TempDir()
	firstPath := filepath.Join(first, "same.txt")
	secondPath := filepath.Join(second, "same.txt")
	if err := os.WriteFile(firstPath, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secondPath, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	onlySecond := filepath.Join(second, "other.txt")
	if err := os.WriteFile(onlySecond, []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.SharedDirs = []SharedDir{{Path: first}, {Path: second}}
	c.reindex()
	rows := indexedRowsNamed(c.fileIdx, "same.txt")
	if len(rows) != 2 {
		t.Fatalf("different hashes = %+v", c.fileIdx)
	}
	paths := map[string]bool{}
	hashes := map[string]bool{}
	for _, row := range rows {
		paths[row.Path] = true
		hashes[row.Hash] = true
	}
	if !paths[firstPath] || !paths[secondPath] || len(hashes) != 2 {
		t.Fatalf("different hashes kept %+v", rows)
	}
	if got, ok := c.fileIdx["other.txt"]; !ok || got.Path != onlySecond {
		t.Fatalf("unique file from the later share missing: %+v", c.fileIdx)
	}
	if c.indexIncomplete {
		t.Fatal("different hashes left the index incomplete")
	}
	c.reindexIncremental()
	if got := indexedRowsNamed(c.fileIdx, "same.txt"); len(got) != 2 {
		t.Fatalf("incremental pass dropped a different hash: %+v", c.fileIdx)
	}
	if c.indexIncomplete {
		t.Fatal("incremental different hashes left the index incomplete")
	}
	hits := c.localSearchHits("same", "")
	if len(hits) != 2 {
		t.Fatalf("search hid a different hash: %+v", hits)
	}
	if _, ok := fileMetaForGet(c.fileIdx, c.config.SharedDirs, "same.txt", "", "", nil); ok {
		t.Fatal("a GET without a hash accepted an ambiguous name")
	}
	want := rows[0]
	got, ok := fileMetaForGet(c.fileIdx, c.config.SharedDirs, "same.txt", want.Hash, "", nil)
	if !ok || got.Path != want.Path || got.Hash != want.Hash {
		t.Fatalf("GET by hash = %+v, %v", got, ok)
	}
}

// TestReindexKeepsOneIdenticalRelativeName checks that the same bytes in two
// shares become one published row, and that the later share's other files
// are still indexed. The watcher must not treat the later copy as a change.
func TestReindexKeepsOneIdenticalRelativeName(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	first := t.TempDir()
	second := t.TempDir()
	firstPath := filepath.Join(first, "same.txt")
	secondPath := filepath.Join(second, "same.txt")
	if err := os.WriteFile(firstPath, []byte("same-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secondPath, []byte("same-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(second, "extra.txt")
	if err := os.WriteFile(extra, []byte("extra"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	dirs := []SharedDir{{Path: first}, {Path: second}}
	c.config.SharedDirs = dirs
	c.reindex()
	got, ok := c.fileIdx["same.txt"]
	if !ok || got.Path != firstPath {
		t.Fatalf("identical duplicate kept %+v", got)
	}
	if row, ok := c.fileIdx["extra.txt"]; !ok || row.Path != extra {
		t.Fatalf("later share file missing: %+v", c.fileIdx)
	}
	if c.indexIncomplete {
		t.Fatal("identical duplicate left the index incomplete")
	}
	indexed := map[string]fileStamp{}
	published := make([]files.FileMeta, 0, len(c.fileIdx))
	for _, meta := range c.fileIdx {
		published = append(published, meta)
		indexed[filepath.Clean(meta.Path)] = fileStamp{size: meta.Size, mtime: meta.Mtime, mtimeNano: meta.MtimeNano}
	}
	changed, err := shareStampChanged(second, indexed, published, dirs, nil)
	if err != nil || changed {
		t.Fatalf("later identical copy looked changed: changed=%v err=%v", changed, err)
	}
}
