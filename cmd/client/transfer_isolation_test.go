package main

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"f2f/internal/session"
)

// TestBinaryDataRejectsAnotherCommunity checks that a frame received on one
// community's session cannot advance a download owned by another community.
func TestBinaryDataRejectsAnotherCommunity(t *testing.T) {
	dir := t.TempDir()
	const peer = "abcdef01"
	const name = "shared.txt"
	c := &Client{
		downloads: map[string]*Download{
			peer + "|" + name: {
				CommunityID: "community-a",
				Name:        name,
				PeerID:      peer,
				Status:      "active",
				Path:        partFile(dir, name),
				Total:       4,
			},
		},
		peers: map[string][]PeerView{
			"community-a": {{PeerID: peer}},
			"community-b": {{PeerID: peer}},
		},
	}
	c.handleBinaryData(peer, "community-b", name, 0, []byte("x"), false)
	dl := c.downloads[peer+"|"+name]
	if dl.Offset != 0 || dl.Status != "active" {
		t.Fatalf("cross-community frame changed transfer: %+v", dl)
	}
	if _, err := os.Stat(partFile(dir, name)); !os.IsNotExist(err) {
		t.Fatalf("cross-community frame created a partial file: %v", err)
	}
}

// TestTransferRowsCannotChangeCommunity checks that the peer/name key cannot
// be reused to move an existing transfer into a different community.
func TestTransferRowsCannotChangeCommunity(t *testing.T) {
	const peer = "abcdef01"
	const name = "shared.txt"
	c := &Client{
		downloads: map[string]*Download{
			peer + "|" + name: {CommunityID: "community-a", Name: name, PeerID: peer, Status: "active"},
		},
		uploads: map[string]*Download{
			peer + "|" + name: {CommunityID: "community-a", Name: name, PeerID: peer, Status: "active", Gen: 7},
		},
	}
	if c.enqueueDownload(peer, "community-b", name, 4, 0, 0) {
		t.Fatal("download row was reused for another community")
	}
	if c.admitUploadAtMetadata(peer, "community-b", name, "", "", "/tmp/shared.txt", 0, 0, 4, 0, "") {
		t.Fatal("upload row was reused for another community")
	}
	if got := c.downloads[peer+"|"+name].CommunityID; got != "community-a" {
		t.Fatalf("download community changed to %q", got)
	}
	if got := c.uploads[peer+"|"+name]; got.CommunityID != "community-a" || got.Gen != 7 {
		t.Fatalf("upload row changed: %+v", got)
	}
}

// TestPickDownloadsUsesCommunityScopedConnections checks that a direct link
// for one community does not make a queued row for another community eligible.
func TestPickDownloadsUsesCommunityScopedConnections(t *testing.T) {
	const peer = "abcdef01"
	items := map[string]*Download{
		"a": {PeerID: peer, CommunityID: "community-a", Name: "a", Status: "queued", QueuedAt: 1},
		"b": {PeerID: peer, CommunityID: "community-b", Name: "b", Status: "queued", QueuedAt: 2},
	}
	connected := map[string]bool{transferConnectionKey(peer, "community-a"): true}
	got := pickDownloadsToStart(items, 0, 2, connected)
	if len(got) != 1 || got[0].Name != "a" {
		t.Fatalf("selected transfers: %+v", got)
	}
}

// TestDownloadCommunityResolutionRejectsAmbiguity checks that an old UI
// request cannot guess between two communities when no community was supplied.
func TestDownloadCommunityResolutionRejectsAmbiguity(t *testing.T) {
	const peer = "abcdef01"
	c := &Client{
		config: Config{Communities: []CommunityConfig{
			{ID: "community-a", Name: "a"},
			{ID: "community-b", Name: "b"},
		}},
		linkCommunity: map[string]string{peer: "community-a"},
		searchResults: map[string][]SearchHit{
			"latest": {{CommunityID: "community-b", PeerID: peer, Name: "shared.txt"}},
		},
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if _, ok := c.resolveDownloadCommunityLocked(peer, nil, "shared.txt", ""); ok {
		t.Fatal("ambiguous community was accepted")
	}
	if got, ok := c.resolveDownloadCommunityLocked(peer, nil, "shared.txt", "community-b"); !ok || got != "community-b" {
		t.Fatalf("explicit community was not accepted: %q %v", got, ok)
	}
}

// failingTransferConn records writes and refuses them immediately. It lets a
// transfer test observe whether a refused batch incorrectly started a GET.
type failingTransferConn struct {
	writes int
}

func (c *failingTransferConn) Read([]byte) (int, error) { return 0, io.EOF }
func (c *failingTransferConn) Write([]byte) (int, error) {
	c.writes++
	return 0, errors.New("test write refused")
}
func (c *failingTransferConn) Close() error                     { return nil }
func (c *failingTransferConn) LocalAddr() net.Addr              { return nil }
func (c *failingTransferConn) RemoteAddr() net.Addr             { return nil }
func (c *failingTransferConn) SetDeadline(time.Time) error      { return nil }
func (c *failingTransferConn) SetReadDeadline(time.Time) error  { return nil }
func (c *failingTransferConn) SetWriteDeadline(time.Time) error { return nil }

// TestMultiDownloadRefusalDoesNotStartEarlierSource checks that a later
// conflicting source cannot leave an earlier source active or write a GET.
func TestMultiDownloadRefusalDoesNotStartEarlierSource(t *testing.T) {
	const (
		peerA     = "aaaaaaaa"
		peerB     = "bbbbbbbb"
		community = "community-a"
		name      = "shared.txt"
	)
	newConn := func(seed byte) (*session.SecureConn, *failingTransferConn, error) {
		raw := &failingTransferConn{}
		sec, err := session.NewSecureConn(raw, bytes.Repeat([]byte{seed}, 32), bytes.Repeat([]byte{seed + 1}, 32))
		return sec, raw, err
	}
	secA, rawA, err := newConn(1)
	if err != nil {
		t.Fatal(err)
	}
	secB, _, err := newConn(3)
	if err != nil {
		t.Fatal(err)
	}
	old := &Download{CommunityID: community, PeerID: peerB, Name: name, Status: "active", Group: "old", Total: 8, End: 8}
	c := &Client{
		config: Config{
			Communities:  []CommunityConfig{{ID: community}},
			DownloadDir:  t.TempDir(),
			MaxDownloads: 2,
		},
		downloads:     map[string]*Download{peerB + "|" + name: old},
		conns:         map[string]*session.SecureConn{peerA: secA, peerB: secB},
		linkCommunity: map[string]string{peerA: community, peerB: community},
		peers:         map[string][]PeerView{community: {{PeerID: peerA}, {PeerID: peerB}}},
		peerScores:    map[string]int64{peerA: 100, peerB: 1},
	}
	if c.startMultiDownload(community, name, 8, []string{peerA, peerB}) {
		t.Fatal("a request with a conflicting source was accepted")
	}
	if rawA.writes != 0 {
		t.Fatalf("refused batch started %d GET(s)", rawA.writes)
	}
	if len(c.downloads) != 1 || c.downloads[peerB+"|"+name] != old {
		t.Fatalf("refused batch changed existing rows: %+v", c.downloads)
	}
}

// TestMultiDownloadDeduplicatesSources checks that repeating a source does
// not make an otherwise valid multi-source request fail. The active row keeps
// the queue below its limit, so this test never writes to a session.
func TestMultiDownloadDeduplicatesSources(t *testing.T) {
	const (
		peerA     = "aaaaaaaa"
		peerB     = "bbbbbbbb"
		peerBusy  = "cccccccc"
		community = "community-a"
	)
	c := &Client{
		config: Config{
			Communities:  []CommunityConfig{{ID: community}},
			DownloadDir:  t.TempDir(),
			MaxDownloads: 1,
		},
		downloads: map[string]*Download{
			peerBusy + "|busy": {CommunityID: community, PeerID: peerBusy, Name: "busy", Status: "active"},
		},
		conns: map[string]*session.SecureConn{
			peerA: {},
			peerB: {},
		},
		linkCommunity: map[string]string{peerA: community, peerB: community},
		peers:         map[string][]PeerView{community: {{PeerID: peerA}, {PeerID: peerB}}},
	}
	if !c.startMultiDownload(community, "shared.txt", 8, []string{peerA, peerA, peerB}) {
		t.Fatal("duplicate source rejected a valid request")
	}
	if got := len(c.downloads); got != 3 {
		t.Fatalf("download rows = %d, want one active and two queued", got)
	}
	for _, peer := range []string{peerA, peerB} {
		if dl := c.downloads[peer+"|shared.txt"]; dl == nil || dl.Status != "queued" || dl.CommunityID != community {
			t.Fatalf("unexpected row for %s: %+v", peer, dl)
		}
	}
}

// TestMultiDownloadBatchRefusalDoesNotPromoteExistingRows checks that a batch
// rejected after an earlier insertion cannot start an unrelated queued row.
func TestMultiDownloadBatchRefusalDoesNotPromoteExistingRows(t *testing.T) {
	const (
		peerA      = "aaaaaaaa"
		peerB      = "bbbbbbbb"
		peerC      = "cccccccc"
		communityA = "community-a"
		communityB = "community-b"
		name       = "shared.txt"
	)
	newConn := func(seed byte) (*session.SecureConn, *failingTransferConn) {
		raw := &failingTransferConn{}
		sec, err := session.NewSecureConn(raw, bytes.Repeat([]byte{seed}, 32), bytes.Repeat([]byte{seed + 1}, 32))
		if err != nil {
			t.Fatal(err)
		}
		return sec, raw
	}
	secA, rawA := newConn(1)
	secB, _ := newConn(3)
	secC, rawC := newConn(5)
	old := &Download{CommunityID: communityB, PeerID: peerB, Name: name, Status: "done", Group: "old", Total: 8, End: 8}
	queued := &Download{CommunityID: communityA, PeerID: peerC, Name: "other.txt", Status: "queued", Total: 4, QueuedAt: 1}
	c := &Client{
		config: Config{
			Communities:  []CommunityConfig{{ID: communityA}},
			DownloadDir:  t.TempDir(),
			MaxDownloads: 1,
		},
		downloads: map[string]*Download{
			peerB + "|" + name:   old,
			peerC + "|other.txt": queued,
		},
		conns:         map[string]*session.SecureConn{peerA: secA, peerB: secB, peerC: secC},
		linkCommunity: map[string]string{peerA: communityA, peerB: communityA, peerC: communityA},
		peers:         map[string][]PeerView{communityA: {{PeerID: peerA}, {PeerID: peerB}, {PeerID: peerC}}},
	}
	rows := []downloadGroupRow{{peerID: peerA, offset: 0, end: 4}, {peerID: peerB, offset: 4, end: 8}}
	if c.enqueueDownloadGroupBatch(communityA, name, 8, rows, "new-group") {
		t.Fatal("batch with a different-community history row was accepted")
	}
	if rawA.writes != 0 || rawC.writes != 0 {
		t.Fatalf("refused batch wrote GETs: new=%d existing=%d", rawA.writes, rawC.writes)
	}
	if len(c.downloads) != 2 || c.downloads[peerB+"|"+name] != old || c.downloads[peerC+"|other.txt"] != queued {
		t.Fatalf("refused batch changed existing rows: %+v", c.downloads)
	}
}
