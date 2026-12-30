package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"f2f/internal/files"
	"f2f/internal/session"
)

// TestSmallMultiSourceRangesCoverExactlyTheFile checks the arithmetic used
// when there are fewer bytes than sources. No source may receive a negative,
// empty, overlapping, or out-of-bounds range.
func TestSmallMultiSourceRangesCoverExactlyTheFile(t *testing.T) {
	for total := int64(1); total <= 20; total++ {
		for count := 1; count <= 8; count++ {
			peers := make([]string, count)
			for i := range peers {
				peers[i] = string(rune('a' + i))
			}
			rows := multiDownloadRows(total, peers)
			var next int64
			var covered int64
			for _, row := range rows {
				if row.offset != next || row.end <= row.offset || row.end > total {
					t.Fatalf("total=%d peers=%d invalid row %+v after offset %d", total, count, row, next)
				}
				next = row.end
				covered += row.end - row.offset
			}
			if next != total || covered != total {
				t.Fatalf("total=%d peers=%d covered=%d next=%d rows=%+v", total, count, covered, next, rows)
			}
		}
	}
}

// TestPartialPathsDoNotAliasCompletedNames verifies that downloading foo
// cannot resume or rename an already completed file named foo.part.
func TestPartialPathsDoNotAliasCompletedNames(t *testing.T) {
	dir := t.TempDir()
	const peer = "abcdef01"
	const community = "community"
	old := []byte("completed foo.part")
	if err := os.WriteFile(filepath.Join(dir, "foo.part"), old, 0600); err != nil {
		t.Fatal(err)
	}
	c := &Client{
		config:    Config{DownloadDir: dir},
		downloads: map[string]*Download{},
		peers:     map[string][]PeerView{community: {{PeerID: peer}}},
	}
	if !c.enqueueDownload(peer, community, "foo", 4, 0, 0) {
		t.Fatal("could not enqueue foo")
	}
	row := c.downloads[peer+"|foo"]
	if row == nil || row.Path == filepath.Join(dir, "foo.part") {
		t.Fatalf("partial path aliases completed name: %+v", row)
	}
	row.Status = "active"
	row.Hash = "bdd1e524e5c90bee91a4f1ac4a087ca0012e36235ab24b5136d2a6388e7ad58b"
	c.handleBinaryData(peer, community, "foo", 0, []byte("new!"), true)
	gotOld, err := os.ReadFile(filepath.Join(dir, "foo.part"))
	if err != nil || string(gotOld) != string(old) {
		t.Fatalf("completed foo.part changed: %q, %v", gotOld, err)
	}
	gotFinal, err := os.ReadFile(filepath.Join(dir, "foo"))
	if err != nil || string(gotFinal) != "new!" {
		t.Fatalf("downloaded foo = %q, %v", gotFinal, err)
	}
}

// TestGroupCompletionFailsClosedWhenARowIsMissing ensures history trimming
// cannot turn a missing source range into a completed multi-source file.
func TestGroupCompletionFailsClosedWhenARowIsMissing(t *testing.T) {
	const peer = "abcdef01"
	dl := &Download{Name: "shared", PeerID: peer, Status: "paused", RangeDone: true, Total: 8, End: 8, Offset: 8, Group: "group", GroupSize: 2, Path: "partial"}
	c := &Client{downloads: map[string]*Download{peer + "|shared": dl}}
	if c.downloadGroupCompleteLocked(dl) {
		t.Fatal("a group with only one of two rows was considered complete")
	}
}

// TestReassignDoesNotExpandAReceivedRange checks that a fully received range
// with a missing EOF is failed rather than reassigned through the whole file.
func TestReassignDoesNotExpandAReceivedRange(t *testing.T) {
	const (
		oldPeer   = "aaaaaaaa"
		newPeer   = "bbbbbbbb"
		community = "community"
		name      = "shared.txt"
	)
	row := &Download{CommunityID: community, PeerID: oldPeer, Name: name, Status: "active", Total: 8, Offset: 4, End: 4, LastData: 1, Path: "partial"}
	c := &Client{
		config:        Config{MaxDownloads: 2},
		downloads:     map[string]*Download{oldPeer + "|" + name: row},
		conns:         map[string]*session.SecureConn{newPeer: {}},
		linkCommunity: map[string]string{newPeer: community},
		peers:         map[string][]PeerView{community: {{PeerID: oldPeer}, {PeerID: newPeer}}},
		peerScores:    map[string]int64{newPeer: 100},
	}
	c.reassignStalled()
	if row.Status != "error" || row.Offset != 4 || row.End != 4 {
		t.Fatalf("received range was changed: %+v", row)
	}
	if _, exists := c.downloads[newPeer+"|"+name]; exists {
		t.Fatal("a replacement GET was created for an already received range")
	}
}

// TestSearchResponseRequiresCurrentRequestGeneration checks that an old peer
// response cannot repopulate results after a newer search generation.
func TestSearchResponseRequiresCurrentRequestGeneration(t *testing.T) {
	const (
		peer      = "abcdef01"
		community = "community"
	)
	c := &Client{
		config:               Config{Communities: []CommunityConfig{{ID: community, Name: "community"}}},
		peers:                map[string][]PeerView{community: {{PeerID: peer}}},
		searchQuery:          "new",
		searchUntil:          time.Now().Add(time.Minute),
		searchGeneration:     2,
		searchPeerGeneration: map[string]uint64{community + "\x00" + peer: 1},
		searchResults:        map[string][]SearchHit{},
	}
	payload, err := json.Marshal(files.SearchResp{Files: []files.FileMeta{{Name: "new.txt", Size: 4}}})
	if err != nil {
		t.Fatal(err)
	}
	c.handleSearchResp(peer, community, payload)
	if len(c.searchResults["latest"]) != 0 {
		t.Fatal("response from an older request was accepted")
	}
	c.searchPeerGeneration[community+"\x00"+peer] = 2
	c.handleSearchResp(peer, community, payload)
	if len(c.searchResults["latest"]) != 1 {
		t.Fatal("response for the current request was rejected")
	}
}

// TestRateLimitRejectsAnOversizedFrame checks that WaitN errors are surfaced
// instead of being discarded and allowing the frame to be written anyway.
func TestRateLimitRejectsAnOversizedFrame(t *testing.T) {
	c := &Client{config: Config{RateLimitGlobal: 1}}
	if err := c.applyRateLimit("peer", 2); err == nil {
		t.Fatal("an frame larger than the limiter burst was accepted")
	}
}

// TestTransferNamesCannotEscapeDownloadDirectory checks that remote names are
// canonical relative paths. In particular, dot components must not turn the
// final publication path into the parent of the download directory.
func TestTransferNamesCannotEscapeDownloadDirectory(t *testing.T) {
	const (
		peer      = "abcdef01"
		community = "community"
	)
	for _, name := range []string{".", "..", "/absolute", "dir/../escape", "dir//file"} {
		c := &Client{
			config:    Config{DownloadDir: t.TempDir()},
			downloads: map[string]*Download{},
			peers:     map[string][]PeerView{community: {{PeerID: peer}}},
		}
		if c.enqueueDownload(peer, community, name, 1, 0, 0) {
			t.Errorf("unsafe transfer name %q was accepted", name)
		}
	}

	c := &Client{
		config:    Config{DownloadDir: t.TempDir()},
		downloads: map[string]*Download{},
		peers:     map[string][]PeerView{community: {{PeerID: peer}}},
	}
	if !c.enqueueDownload(peer, community, "docs/file.txt", 1, 0, 0) {
		t.Fatal("a canonical relative file name was rejected")
	}
}

// TestInvalidLegacyTransferNameFailsClosed checks the final publication guard
// independently of request validation, so an old in-memory row cannot escape.
func TestInvalidLegacyTransferNameFailsClosed(t *testing.T) {
	const (
		peer      = "abcdef01"
		community = "community"
	)
	dir := t.TempDir()
	partial := filepath.Join(dir, ".partial")
	if err := os.WriteFile(partial, []byte("old!"), 0600); err != nil {
		t.Fatal(err)
	}
	row := &Download{
		CommunityID: community,
		PeerID:      peer,
		Name:        "..",
		Status:      "active",
		Total:       4,
		Path:        partial,
	}
	c := &Client{
		config:    Config{DownloadDir: dir},
		downloads: map[string]*Download{peer + "|foo": row},
		peers:     map[string][]PeerView{community: {{PeerID: peer}}},
	}
	c.handleBinaryData(peer, community, "foo", 0, []byte("new!"), true)
	if row.Status != "error" || row.Path != partial {
		t.Fatalf("invalid legacy name was published: %+v", row)
	}
}

// TestPartialPathSaltPreventsCrossProcessResume checks that a stale hidden
// file from an earlier process is never adopted by a new request.
func TestPartialPathSaltPreventsCrossProcessResume(t *testing.T) {
	const (
		peer      = "abcdef01"
		community = "community"
	)
	dir := t.TempDir()
	newClient := func() *Client {
		return &Client{config: Config{DownloadDir: dir}, downloads: map[string]*Download{}}
	}
	first := newClient()
	if !first.enqueueDownload(peer, community, "foo", 4, -1, 0) {
		t.Fatal("could not create first request")
	}
	oldPath := first.downloads[peer+"|foo"].Path
	if err := os.WriteFile(oldPath, []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	second := newClient()
	if !second.enqueueDownload(peer, community, "foo", 4, -1, 0) {
		t.Fatal("could not create request after restart")
	}
	row := second.downloads[peer+"|foo"]
	if row.Path == oldPath || row.Offset != 0 {
		t.Fatalf("restart resumed a stale partial: old=%s new=%+v", oldPath, row)
	}
}

// TestCompletedDownloadKeepsAnExistingDestination checks that a finished
// download does not replace a file already stored under the same basename.
func TestCompletedDownloadKeepsAnExistingDestination(t *testing.T) {
	const (
		peer      = "abcdef01"
		community = "community"
	)
	dir := t.TempDir()
	final := filepath.Join(dir, "foo")
	if err := os.WriteFile(final, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	c := &Client{
		config:    Config{DownloadDir: dir},
		downloads: map[string]*Download{},
		peers:     map[string][]PeerView{community: {{PeerID: peer}}},
	}
	if !c.enqueueDownload(peer, community, "foo", 4, 0, 0) {
		t.Fatal("could not enqueue download")
	}
	row := c.downloads[peer+"|foo"]
	row.Status = "active"
	row.Hash = "bdd1e524e5c90bee91a4f1ac4a087ca0012e36235ab24b5136d2a6388e7ad58b"
	c.handleBinaryData(peer, community, "foo", 0, []byte("new!"), true)
	if row.Status != "done" {
		t.Fatalf("download did not finish beside the existing file: %+v", row)
	}
	kept, err := os.ReadFile(final)
	if err != nil || string(kept) != "keep" {
		t.Fatalf("existing destination changed: %q %v", kept, err)
	}
	if row.Path == final {
		t.Fatal("download replaced the existing destination")
	}
	got, err := os.ReadFile(row.Path)
	if err != nil || string(got) != "new!" {
		t.Fatalf("published copy = %q %v", got, err)
	}
}

// TestPublicationRejectsTrailingPartialBytes checks the final file-length
// invariant independently of the range bookkeeping.
func TestPublicationRejectsTrailingPartialBytes(t *testing.T) {
	const (
		peer      = "abcdef01"
		community = "community"
	)
	dir := t.TempDir()
	partial := partFileUnique(dir, "foo", "test-token")
	if err := os.WriteFile(partial, []byte("eight bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	row := &Download{
		CommunityID: community,
		PeerID:      peer,
		Name:        "foo",
		Status:      "active",
		Total:       4,
		Offset:      4,
		Path:        partial,
	}
	c := &Client{
		config:    Config{DownloadDir: dir},
		downloads: map[string]*Download{peer + "|foo": row},
		peers:     map[string][]PeerView{community: {{PeerID: peer}}},
	}
	c.handleBinaryData(peer, community, "foo", 4, nil, true)
	if row.Status != "error" {
		t.Fatalf("oversized partial was published: %+v", row)
	}
	if _, err := os.Stat(filepath.Join(dir, "foo")); !os.IsNotExist(err) {
		t.Fatalf("final file exists after length failure: %v", err)
	}
}

// TestInterruptedDownloadResumesExistingPartial checks that a repeated offer
// does not replace an interrupted row with a fresh path and offset.
func TestInterruptedDownloadResumesExistingPartial(t *testing.T) {
	const (
		peer      = "abcdef01"
		community = "community"
	)
	dir := t.TempDir()
	path := partFileUnique(dir, "foo", "existing-token")
	row := &Download{
		CommunityID: community,
		PeerID:      peer,
		Name:        "foo",
		Total:       8,
		Offset:      4,
		End:         8,
		Status:      "interrupted",
		Path:        path,
	}
	c := &Client{
		config:    Config{DownloadDir: dir},
		downloads: map[string]*Download{peer + "|foo": row},
	}
	if !c.enqueueDownload(peer, community, "foo", 8, -1, 0) {
		t.Fatal("interrupted download could not be resumed")
	}
	got := c.downloads[peer+"|foo"]
	if got != row || got.Status != "queued" || got.Path != path || got.Offset != 4 {
		t.Fatalf("interrupted row was replaced: %+v", got)
	}
}

// TestRemoveSharedDirRevokesExactUploads checks that removing a share cannot
// leave a queued or active exact-mode upload to run later.
func TestRemoveSharedDirRevokesExactUploads(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	path := filepath.Join(root, "visible.txt")
	if err := os.WriteFile(path, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	c.config.Communities = []CommunityConfig{{ID: "community", Name: "community", Secret: "secret"}}
	c.config.SharedDirs = []SharedDir{{Path: root}}
	c.indexPaused.Store(true)
	for _, status := range []string{"queued", "active"} {
		name := status + ".txt"
		c.uploads["peer|"+name] = &Download{
			CommunityID: "community",
			PeerID:      "peer",
			Name:        name,
			Status:      status,
			LocalRoot:   root,
			LocalName:   "visible.txt",
			LocalPath:   path,
			LocalMtime:  info.ModTime().Unix(),
			LocalHash:   "not-used-by-this-revocation-test",
		}
	}
	c.removeSharedDir(root, "")
	for key, up := range c.uploads {
		if up.Status != "error" {
			t.Fatalf("upload %s survived share removal: %+v", key, up)
		}
	}
}
