package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"f2f/internal/files"
)

// TestStateListsKeepAStableOrder checks that participant and transfer rows
// keep the same order across refreshes, even when the stored maps do not.
func TestStateListsKeepAStableOrder(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const communityID = "community-order"
	c.config.Communities = []CommunityConfig{{ID: communityID, Name: "ordre", Secret: "secret-ordre"}}
	c.peers[communityID] = []PeerView{
		{PeerID: "peer-c", Name: "zoe"},
		{PeerID: "peer-a", Name: "alice"},
		{PeerID: "peer-b", Name: "bruno"},
	}
	c.downloads = map[string]*Download{
		"later":  {Name: "b.txt", PeerID: "peer-b", Started: 20, Status: "queued"},
		"early":  {Name: "a.txt", PeerID: "peer-a", Started: 10, Status: "active"},
		"same-b": {Name: "c.txt", PeerID: "peer-b", Started: 10, Status: "done"},
		"same-a": {Name: "c.txt", PeerID: "peer-a", Started: 10, Status: "paused"},
	}
	c.uploads = map[string]*Download{
		"up-b": {Name: "out.txt", PeerID: "peer-b", Started: 30, Status: "queued"},
		"up-a": {Name: "out.txt", PeerID: "peer-a", Started: 30, Status: "active"},
	}

	first := readStateLists(t, c)
	// Reverse the stored peer slice. The snapshot must still follow peer ids.
	c.peers[communityID] = []PeerView{
		{PeerID: "peer-b", Name: "bruno"},
		{PeerID: "peer-c", Name: "zoe"},
		{PeerID: "peer-a", Name: "alice"},
	}
	second := readStateLists(t, c)
	if got, want := peerIDs(first.peers), []string{"peer-a", "peer-b", "peer-c"}; !sameStrings(got, want) {
		t.Fatalf("peer order = %v, want %v", got, want)
	}
	if !sameStrings(peerIDs(first.peers), peerIDs(second.peers)) {
		t.Fatalf("peer order changed: %v then %v", peerIDs(first.peers), peerIDs(second.peers))
	}
	wantDown := []string{"a.txt|peer-a", "c.txt|peer-a", "c.txt|peer-b", "b.txt|peer-b"}
	if got := transferKeys(first.downloads); !sameStrings(got, wantDown) {
		t.Fatalf("download order = %v, want %v", got, wantDown)
	}
	if !sameStrings(transferKeys(first.downloads), transferKeys(second.downloads)) {
		t.Fatalf("download order changed: %v then %v", transferKeys(first.downloads), transferKeys(second.downloads))
	}
	wantUp := []string{"out.txt|peer-a", "out.txt|peer-b"}
	if got := transferKeys(first.uploads); !sameStrings(got, wantUp) {
		t.Fatalf("upload order = %v, want %v", got, wantUp)
	}

	rec := httptest.NewRecorder()
	c.handleDownloads(rec, httptest.NewRequest(http.MethodGet, "/downloads", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /downloads: %d %s", rec.Code, rec.Body.String())
	}
	var downloads []Download
	if err := json.Unmarshal(rec.Body.Bytes(), &downloads); err != nil {
		t.Fatal(err)
	}
	if got := transferKeys(downloads); !sameStrings(got, wantDown) {
		t.Fatalf("/downloads order = %v, want %v", got, wantDown)
	}
}

// TestDownloadsForUIMergesMultiSourceGroup checks that the transfer list
// shows one row for a file fetched from several peers, with the bytes and
// speeds added together.
func TestDownloadsForUIMergesMultiSourceGroup(t *testing.T) {
	now := time.Now()
	rows := downloadsForUI(map[string]*Download{
		"a": {Name: "film.iso", PeerID: "peer-b", Hash: "abc", Status: "active", Total: 100, Start: 50, End: 100, Offset: 70, Speed: 20, Started: 10, Group: "multi-1", GroupSize: 2},
		"b": {Name: "film.iso", PeerID: "peer-a", Hash: "abc", Status: "active", Total: 100, Start: 0, End: 50, Offset: 20, Speed: 10, Started: 10, Group: "multi-1", GroupSize: 2},
		"c": {Name: "solo.txt", PeerID: "peer-a", Status: "queued", Total: 4, Offset: 0, Started: 11},
	}, now)
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[0].Name != "film.iso" || rows[0].Sources != 2 || rows[0].Offset != 40 || rows[0].Speed != 30 || rows[0].Status != "active" || rows[0].PeerID != "peer-a" {
		t.Fatalf("merged row = %+v", rows[0])
	}
	if rows[1].Name != "solo.txt" || rows[1].Sources != 0 {
		t.Fatalf("single-source row = %+v", rows[1])
	}
}

// TestTransferPageGroupsMultiSourceRows checks that the transfers list paints
// one line for a file that arrived from several sources.
func TestTransferPageGroupsMultiSourceRows(t *testing.T) {
	if !strings.Contains(homePage, "d.sources > 1") || !strings.Contains(homePage, "T.search_sources") {
		t.Fatal("multi-source downloads are still painted one source at a time")
	}
}

// TestSearchListsKeepAStableOrder checks that the three search lists keep the
// same order when the stored hits arrive in a different order, and that the
// recent-name cap keeps the first rows of that order.
func TestSearchListsKeepAStableOrder(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.searchResults["latest"] = []SearchHit{
		{CommunityID: "comm-b", Name: "zeta.txt", Size: 2, Hash: "h2", PeerID: "peer-b"},
		{Name: "Beta.txt", Size: 4, Path: "/share/b/Beta.txt", Local: true},
		{CommunityID: "comm-a", Name: "alpha.txt", Size: 8, Hash: "hb", PeerID: "peer-b", Seen: true},
		{CommunityID: "comm-a", Name: "Alpha.txt", Size: 3, Hash: "h1", PeerID: "peer-b"},
		{Name: "alpha.txt", Size: 4, Path: "/share/a/alpha.txt", Local: true},
		{CommunityID: "comm-a", Name: "alpha.txt", Size: 8, Hash: "ha", PeerID: "peer-a", Seen: true},
		{CommunityID: "comm-a", Name: "Alpha.txt", Size: 3, Hash: "h1", PeerID: "peer-a"},
		{Name: "alpha.txt", Size: 1, Path: "/share/z/alpha.txt", Local: true},
	}

	rec := httptest.NewRecorder()
	c.handleState(rec, httptest.NewRequest(http.MethodGet, "/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /state: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Search []SearchHit `json:"search"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"local|alpha.txt|1|/share/z/alpha.txt",
		"local|alpha.txt|4|/share/a/alpha.txt",
		"local|Beta.txt|4|/share/b/Beta.txt",
		"live|comm-a|Alpha.txt|3|h1|peer-a",
		"live|comm-a|Alpha.txt|3|h1|peer-b",
		"live|comm-b|zeta.txt|2|h2|peer-b",
		"seen|comm-a|alpha.txt|8|ha|peer-a",
		"seen|comm-a|alpha.txt|8|hb|peer-b",
	}
	if got := searchHitKeys(body.Search); !sameStrings(got, want) {
		t.Fatalf("search order = %v, want %v", got, want)
	}
	// The stored slice keeps arrival order so the live-offer budget can still
	// drop the oldest offers.
	if c.searchResults["latest"][0].Name != "zeta.txt" {
		t.Fatalf("stored search order changed: %+v", c.searchResults["latest"])
	}

	filesBy := map[string][]networkFile{
		"comm-b": {{PeerID: "peer-b", Meta: files.FileMeta{Name: "zeta.txt", Size: 2, Hash: "h2"}}},
		"comm-a": {
			{PeerID: "peer-b", Meta: files.FileMeta{Name: "alpha.txt", Size: 8, Hash: "hb"}},
			{PeerID: "peer-a", Meta: files.FileMeta{Name: "Alpha.txt", Size: 3, Hash: "h1"}},
		},
	}
	comms := []CommunityConfig{{ID: "comm-b"}, {ID: "comm-a"}}
	seen := collectSeenHits(filesBy, comms, "a", "", "self", nil, 2)
	if got := searchHitKeys(seen); !sameStrings(got, []string{
		"seen|comm-a|Alpha.txt|3|h1|peer-a",
		"seen|comm-a|alpha.txt|8|hb|peer-b",
	}) {
		t.Fatalf("seen order = %v", got)
	}
}

// searchHitKeys returns one stable label per search hit, in list order.
func searchHitKeys(hits []SearchHit) []string {
	keys := make([]string, 0, len(hits))
	for _, hit := range hits {
		switch {
		case hit.Local:
			keys = append(keys, "local|"+hit.Name+"|"+strconv.FormatInt(hit.Size, 10)+"|"+hit.Path)
		case hit.Seen:
			keys = append(keys, "seen|"+hit.CommunityID+"|"+hit.Name+"|"+strconv.FormatInt(hit.Size, 10)+"|"+hit.Hash+"|"+hit.PeerID)
		default:
			keys = append(keys, "live|"+hit.CommunityID+"|"+hit.Name+"|"+strconv.FormatInt(hit.Size, 10)+"|"+hit.Hash+"|"+hit.PeerID)
		}
	}
	return keys
}

// stateLists is the ordered subset of /state checked by the list-order test.
type stateLists struct {
	peers     []map[string]any
	downloads []Download
	uploads   []Download
}

// readStateLists loads one /state snapshot and extracts the ordered lists.
func readStateLists(t *testing.T, c *Client) stateLists {
	t.Helper()
	rec := httptest.NewRecorder()
	c.handleState(rec, httptest.NewRequest(http.MethodGet, "/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /state: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Peers     map[string][]map[string]any `json:"peers"`
		Downloads []Download                  `json:"downloads"`
		Uploads   []Download                  `json:"uploads"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return stateLists{peers: body.Peers["community-order"], downloads: body.Downloads, uploads: body.Uploads}
}

// peerIDs returns the peer identifiers in snapshot order.
func peerIDs(peers []map[string]any) []string {
	ids := make([]string, 0, len(peers))
	for _, peer := range peers {
		id, _ := peer["peer_id"].(string)
		ids = append(ids, id)
	}
	return ids
}

// transferKeys returns name and peer pairs in snapshot order.
func transferKeys(rows []Download) []string {
	keys := make([]string, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, row.Name+"|"+row.PeerID)
	}
	return keys
}

// sameStrings reports whether two ordered string lists are identical.
func sameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
