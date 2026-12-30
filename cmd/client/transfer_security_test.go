package main

import (
	"os"
	"path/filepath"
	"testing"

	"f2f/internal/session"
)

// TestExactUploadRejectsMissingStamp ensures a share-rooted upload cannot
// silently select the compatibility open when its metadata is incomplete.
func TestExactUploadRejectsMissingStamp(t *testing.T) {
	c := &Client{}
	root := t.TempDir()
	path := filepath.Join(root, "visible.txt")
	if err := os.WriteFile(path, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, stamp := range []struct {
		mtime int64
		hash  string
	}{{-1, ""}, {0, ""}, {0, "not-a-sha256"}} {
		if c.admitUploadAtMetadata("peer0123", "community", "visible.txt", root, "visible.txt", path, 0, 0, 7, stamp.mtime, stamp.hash) {
			t.Fatalf("accepted incomplete exact stamp %+v", stamp)
		}
	}
	if len(c.uploads) != 0 {
		t.Fatalf("invalid stamps created upload rows: %+v", c.uploads)
	}
}

// TestMultiSourceWaitsForEveryRange verifies that one source finishing its
// range cannot rename or mark the shared partial file complete prematurely.
func TestMultiSourceWaitsForEveryRange(t *testing.T) {
	dir := t.TempDir()
	const community = "community"
	const name = "shared.txt"
	peerA := "aaaaaaaa"
	peerB := "bbbbbbbb"
	part := partFile(dir, name)
	final := filepath.Join(dir, name)
	c := &Client{
		config: Config{DownloadDir: dir, Communities: []CommunityConfig{{ID: community}}},
		downloads: map[string]*Download{
			peerA + "|" + name: {CommunityID: community, Name: name, PeerID: peerA, Hash: "e5c1edb50ff8b4fcc3ead3a845ffbe1ad51c9dae5d44335a5c333b57ac8df062", Status: "active", Path: part, Total: 8, End: 4, Group: "group"},
			peerB + "|" + name: {CommunityID: community, Name: name, PeerID: peerB, Hash: "e5c1edb50ff8b4fcc3ead3a845ffbe1ad51c9dae5d44335a5c333b57ac8df062", Status: "active", Path: part, Total: 8, End: 8, Offset: 4, Group: "group"},
		},
		peers:      map[string][]PeerView{community: {{PeerID: peerA}, {PeerID: peerB}}},
		peerScores: map[string]int64{},
		conns:      map[string]*session.SecureConn{},
	}

	c.handleBinaryData(peerA, community, name, 0, []byte("aaaa"), true)
	if got := c.downloads[peerA+"|"+name]; got.Status != "paused" || !got.RangeDone {
		t.Fatalf("first source state = %+v", got)
	}
	if _, err := os.Stat(final); !os.IsNotExist(err) {
		t.Fatalf("partial file was finalized after first source: %v", err)
	}
	body, err := os.ReadFile(part)
	if err != nil || string(body) != "aaaa" {
		t.Fatalf("partial body = %q, %v", body, err)
	}

	c.handleBinaryData(peerB, community, name, 4, []byte("bbbb"), true)
	body, err = os.ReadFile(final)
	if err != nil || string(body) != "aaaabbbb" {
		t.Fatalf("completed body = %q, %v", body, err)
	}
	for _, peer := range []string{peerA, peerB} {
		dl := c.downloads[peer+"|"+name]
		if dl.Status != "done" || dl.Path != final || dl.RangeDone {
			t.Fatalf("final row for %s = %+v", peer, dl)
		}
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatalf("partial path remains after rename: %v", err)
	}
}

// TestEarlyEOFDoesNotCompleteDownload checks that a truncated source cannot
// make the receiver rename an incomplete file.
func TestEarlyEOFDoesNotCompleteDownload(t *testing.T) {
	dir := t.TempDir()
	const community = "community"
	const name = "short.txt"
	peer := "peer0123"
	part := partFile(dir, name)
	c := &Client{
		config: Config{DownloadDir: dir, Communities: []CommunityConfig{{ID: community}}},
		downloads: map[string]*Download{
			peer + "|" + name: {CommunityID: community, Name: name, PeerID: peer, Status: "active", Path: part, Total: 8},
		},
		peers:      map[string][]PeerView{community: {{PeerID: peer}}},
		peerScores: map[string]int64{},
		conns:      map[string]*session.SecureConn{},
	}
	c.handleBinaryData(peer, community, name, 0, nil, true)
	if got := c.downloads[peer+"|"+name]; got.Status != "error" {
		t.Fatalf("early EOF state = %+v", got)
	}
	if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
		t.Fatalf("early EOF finalized a file: %v", err)
	}
}

// TestEmptyDownloadCreatesTheFinalFile verifies that a valid zero-length EOF
// is not left waiting for a data chunk that can never arrive.
func TestEmptyDownloadCreatesTheFinalFile(t *testing.T) {
	dir := t.TempDir()
	const community = "community"
	const name = "empty.txt"
	peer := "peer0123"
	part := partFile(dir, name)
	c := &Client{
		config: Config{DownloadDir: dir, Communities: []CommunityConfig{{ID: community}}},
		downloads: map[string]*Download{
			peer + "|" + name: {CommunityID: community, Name: name, PeerID: peer, Hash: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", Status: "active", Path: part, Total: 0},
		},
		peers:      map[string][]PeerView{community: {{PeerID: peer}}},
		peerScores: map[string]int64{},
		conns:      map[string]*session.SecureConn{},
	}
	c.handleBinaryData(peer, community, name, 0, nil, true)
	body, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil || len(body) != 0 {
		t.Fatalf("empty final file = %q, %v", body, err)
	}
	if got := c.downloads[peer+"|"+name]; got.Status != "done" || got.Path != filepath.Join(dir, name) {
		t.Fatalf("empty download state = %+v", got)
	}
}

// TestLegacyDownloadPathsCannotWriteOutsideTheDownloadRoot checks that a
// row-controlled path cannot turn a peer chunk into an outside write.
func TestLegacyDownloadPathsCannotWriteOutsideTheDownloadRoot(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.part")
	const community = "community"
	const peer = "peer0123"
	row := &Download{CommunityID: community, PeerID: peer, Name: "foo", Status: "active", Path: outside, Total: 4}
	c := &Client{
		config:    Config{DownloadDir: dir, Communities: []CommunityConfig{{ID: community}}},
		downloads: map[string]*Download{peer + "|foo": row},
		peers:     map[string][]PeerView{community: {{PeerID: peer}}},
		conns:     map[string]*session.SecureConn{},
	}
	c.handleBinaryData(peer, community, "foo", 0, []byte("data"), false)
	if row.Status != "error" || row.Offset != 0 {
		t.Fatalf("outside legacy row was advanced: %+v", row)
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatalf("outside partial was created: %v", err)
	}
}

// TestFinalAliasedDownloadPathCannotBypassPublicationChecks checks that a row
// whose partial path is already the final name is failed, not marked complete.
func TestFinalAliasedDownloadPathCannotBypassPublicationChecks(t *testing.T) {
	dir := t.TempDir()
	final := filepath.Join(dir, "foo")
	if err := os.WriteFile(final, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	const community = "community"
	const peer = "peer0123"
	row := &Download{CommunityID: community, PeerID: peer, Name: "foo", Status: "active", Path: final, Total: 4}
	c := &Client{
		config:    Config{DownloadDir: dir, Communities: []CommunityConfig{{ID: community}}},
		downloads: map[string]*Download{peer + "|foo": row},
		peers:     map[string][]PeerView{community: {{PeerID: peer}}},
		conns:     map[string]*session.SecureConn{},
	}
	c.handleBinaryData(peer, community, "foo", 0, []byte("data"), true)
	if row.Status != "error" {
		t.Fatalf("aliased row was published: %+v", row)
	}
	body, err := os.ReadFile(final)
	if err != nil || string(body) != "keep" {
		t.Fatalf("final file was changed: %q, %v", body, err)
	}
}

// TestDeleteDownloadCancelsWholeLegacyGroup checks that differing legacy paths
// cannot leave one source of a multi-source file alive after deletion.
func TestDeleteDownloadCancelsWholeLegacyGroup(t *testing.T) {
	dir := t.TempDir()
	const community = "community"
	const name = "shared.txt"
	peerA, peerB := "aaaaaaaa", "bbbbbbbb"
	pathA := filepath.Join(dir, "first.part")
	pathB := filepath.Join(dir, "second.part")
	for _, path := range []string{pathA, pathB} {
		if err := os.WriteFile(path, []byte("partial"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	c := &Client{
		config: Config{DownloadDir: dir},
		downloads: map[string]*Download{
			peerA + "|" + name: {CommunityID: community, Name: name, PeerID: peerA, Status: "active", Path: pathA, Total: 8, Group: "group", GroupSize: 2},
			peerB + "|" + name: {CommunityID: community, Name: name, PeerID: peerB, Status: "queued", Path: pathB, Total: 8, Group: "group", GroupSize: 2},
		},
		conns: map[string]*session.SecureConn{},
	}
	if !c.deleteDownload(peerA, name) {
		t.Fatal("group deletion was refused")
	}
	if len(c.downloads) != 0 {
		t.Fatalf("group rows remain: %+v", c.downloads)
	}
	for _, path := range []string{pathA, pathB} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("group partial %s remains: %v", path, err)
		}
	}
}

// TestForgetCommunityRetiresDownloads checks that leaving a community cannot
// leave active rows or partial files attached to the departed room.
func TestForgetCommunityRetiresDownloads(t *testing.T) {
	c, comm := newLateCommunityClient(t, "http://127.0.0.1:1")
	dir := t.TempDir()
	leftPath := partFileUnique(dir, "left.txt", "leave-test")
	keepPath := filepath.Join(dir, "keep.part")
	for _, path := range []string{leftPath, keepPath} {
		if err := os.WriteFile(path, []byte("partial"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	c.mu.Lock()
	c.config.DownloadDir = dir
	c.downloads = map[string]*Download{
		"left|left.txt": {CommunityID: comm.ID, PeerID: "left", Name: "left.txt", Status: "active", Path: leftPath, Total: 8},
		"keep|keep.txt": {CommunityID: "other", PeerID: "keep", Name: "keep.txt", Status: "queued", Path: keepPath, Total: 8},
	}
	c.mu.Unlock()
	c.forgetCommunity(comm.ID, comm.Name)
	c.mu.RLock()
	_, leftPresent := c.downloads["left|left.txt"]
	_, keepPresent := c.downloads["keep|keep.txt"]
	c.mu.RUnlock()
	if leftPresent || !keepPresent {
		t.Fatalf("leave retained the wrong download rows: left=%v keep=%v", leftPresent, keepPresent)
	}
	if _, err := os.Stat(leftPath); !os.IsNotExist(err) {
		t.Fatalf("departed partial remains: %v", err)
	}
	if _, err := os.Stat(keepPath); err != nil {
		t.Fatalf("another community's partial was removed: %v", err)
	}
}

// TestEmptyDownloadRejectsANonemptyPartial verifies that an old partial file
// cannot be renamed over a different file merely because the new size is zero.
func TestEmptyDownloadRejectsANonemptyPartial(t *testing.T) {
	dir := t.TempDir()
	const community = "community"
	const name = "empty.txt"
	peer := "peer0123"
	part := partFile(dir, name)
	if err := os.WriteFile(part, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	c := &Client{
		config: Config{DownloadDir: dir, Communities: []CommunityConfig{{ID: community}}},
		downloads: map[string]*Download{
			peer + "|" + name: {CommunityID: community, Name: name, PeerID: peer, Status: "active", Path: part, Total: 0},
		},
		peers:      map[string][]PeerView{community: {{PeerID: peer}}},
		peerScores: map[string]int64{},
		conns:      map[string]*session.SecureConn{},
	}
	c.handleBinaryData(peer, community, name, 0, nil, true)
	if got := c.downloads[peer+"|"+name]; got.Status != "error" {
		t.Fatalf("nonempty partial state = %+v", got)
	}
	body, err := os.ReadFile(part)
	if err != nil || string(body) != "old" {
		t.Fatalf("partial was changed: %q, %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
		t.Fatalf("refused empty download published a final file: %v", err)
	}
}
