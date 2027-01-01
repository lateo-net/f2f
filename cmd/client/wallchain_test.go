package main

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"f2f/internal/index"
)

// TestFoldWallReplaysOnce checks that a second identical reaction or report
// does not multiply, that the signer replaces the name inside a message,
// and that a delete from anyone else is kept in the log but not applied.
func TestFoldWallReplaysOnce(t *testing.T) {
	const secret = "communauté-secrète"
	const author = "aaaaaaaaaaaaaaaa"
	const other = "bbbbbbbbbbbbbbbb"
	const mod = "cccccccccccccccc"
	msgBlob, err := index.EncryptWall(secret, ChatMsg{From: "pretend", Name: "Ada", Text: "salut", TS: 10})
	if err != nil {
		t.Fatal(err)
	}
	onBlob, err := index.EncryptWall(secret, map[string]any{"ts": 10, "name": "ok", "on": true})
	if err != nil {
		t.Fatal(err)
	}
	reportBlob, err := index.EncryptWall(secret, map[string]any{"ts": 10})
	if err != nil {
		t.Fatal(err)
	}
	deleteBlob := reportBlob
	page := wallDownload{}
	add := func(peer, kind string, blob []byte) {
		page.Records = append(page.Records, wallRec{
			Hash: kind + peer, PeerID: peer, Kind: kind, Body: base64.StdEncoding.EncodeToString(blob),
		})
	}
	add(author, "msg", msgBlob)
	add(other, "react", onBlob)
	add(other, "react", onBlob)
	add(other, "report", reportBlob)
	add(other, "report", reportBlob)
	add(author, "report", reportBlob)
	page.Records[3].At = 1700000000
	add(other, "delete", deleteBlob)
	got, reports := foldWallChain([]string{secret}, mod, nil, page.Records)
	if len(got) != 1 || got[0].From != author || got[0].Name != "Ada" || got[0].Text != "salut" {
		t.Fatalf("message: %+v", got)
	}
	if len(got[0].Reactions["ok"]) != 1 || got[0].Reactions["ok"][0] != other {
		t.Fatalf("reactions: %+v", got[0].Reactions)
	}
	if got[0].Reports != 2 {
		t.Fatalf("reports counted %d", got[0].Reports)
	}
	if len(reports) != 2 || reports[0].Peer != other || reports[0].At != 1700000000 || reports[0].TS != 10 || reports[0].Text != "salut" || reports[1].Peer != author || reports[1].Text != "salut" {
		t.Fatalf("report lines: %+v", reports)
	}
	if reports[0].Author != author || reports[0].Name != "Ada" || reports[1].Author != author || reports[1].Name != "Ada" {
		t.Fatalf("report authors: %+v", reports)
	}
	const bot = "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	add(bot, "report", reportBlob)
	got, reports = foldWallChain([]string{secret}, mod, nil, page.Records)
	if len(reports) != 3 || reports[2].Peer != bot || reports[2].Author != author || reports[2].Text != "salut" {
		t.Fatalf("bot report: %+v", reports)
	}
	if got[0].Reports != 3 {
		t.Fatalf("bot report count %d", got[0].Reports)
	}
	add(mod, "delete", deleteBlob)
	got, reports = foldWallChain([]string{secret}, mod, nil, page.Records)
	if len(got) != 0 {
		t.Fatalf("moderator delete left %+v", got)
	}
	if len(reports) != 0 {
		t.Fatalf("moderator delete left reports: %+v", reports)
	}
	local := []ChatMsg{
		{From: "peer", Text: "live", TS: 3, Pending: true},
		{From: author, Text: "mien", TS: 4, Pending: true},
	}
	merged := mergeWallView([]ChatMsg{{From: author, Text: "salut", TS: 10}}, local, author, false)
	if len(merged) != 2 || !merged[1].Pending || merged[1].Text != "mien" {
		t.Fatalf("pending: %+v", merged)
	}
	kept := dropForeignPending(local, author)
	if len(kept) != 1 || kept[0].Text != "mien" {
		t.Fatalf("foreign pending: %+v", kept)
	}
	enc, _ := json.Marshal(merged)
	if !json.Valid(enc) {
		t.Fatal("merge is not json")
	}
}

// TestFoldWallIgnoreKeepsTheMessage checks that only the moderator dismisses
// a report, that the post stays, and that a later report is listed again.
func TestFoldWallIgnoreKeepsTheMessage(t *testing.T) {
	const secret = "communauté-secrète"
	const author = "aaaaaaaaaaaaaaaa"
	const other = "bbbbbbbbbbbbbbbb"
	const mod = "cccccccccccccccc"
	msgBlob, err := index.EncryptWall(secret, ChatMsg{Text: "salut", TS: 10})
	if err != nil {
		t.Fatal(err)
	}
	reportBlob, err := index.EncryptWall(secret, map[string]any{"ts": 10})
	if err != nil {
		t.Fatal(err)
	}
	var recs []wallRec
	add := func(peer, kind string, blob []byte) {
		recs = append(recs, wallRec{
			Hash: kind + peer, PeerID: peer, Kind: kind, Body: base64.StdEncoding.EncodeToString(blob),
		})
	}
	add(author, "msg", msgBlob)
	add(other, "report", reportBlob)
	add(other, "ignore", reportBlob)
	got, reports := foldWallChain([]string{secret}, mod, nil, recs)
	if len(got) != 1 || got[0].Text != "salut" || got[0].Reports != 1 {
		t.Fatalf("stranger ignore: %+v", got)
	}
	if len(reports) != 1 || reports[0].TS != 10 || reports[0].Peer != other || reports[0].Text != "salut" || reports[0].Author != author {
		t.Fatalf("stranger ignore cleared %+v", reports)
	}
	add(mod, "ignore", reportBlob)
	got, reports = foldWallChain([]string{secret}, mod, nil, recs)
	if len(got) != 1 || got[0].Text != "salut" || got[0].Reports != 0 {
		t.Fatalf("moderator ignore: %+v", got)
	}
	if len(reports) != 0 {
		t.Fatalf("moderator ignore left %+v", reports)
	}
	add(other, "report", reportBlob)
	got, reports = foldWallChain([]string{secret}, mod, nil, recs)
	if len(got) != 1 || got[0].Text != "salut" || got[0].Reports != 1 || len(reports) != 1 || reports[0].Peer != other {
		t.Fatalf("later report: msgs %+v reports %+v", got, reports)
	}
}

// TestClipWallReportsKeepsTheNewest checks the moderator list stays bounded
// and that a long post is cut without dropping the newest report.
func TestClipWallReportsKeepsTheNewest(t *testing.T) {
	in := make([]wallReport, wallReportCap+5)
	for i := range in {
		in[i] = wallReport{Peer: "p", At: int64(i + 1), Text: strings.Repeat("é", wallReportTextCap+3)}
	}
	out := clipWallReports(in)
	if len(out) != wallReportCap {
		t.Fatalf("len %d", len(out))
	}
	if out[0].At != int64(wallReportCap+5) || out[len(out)-1].At != 6 {
		t.Fatalf("order first=%d last=%d", out[0].At, out[len(out)-1].At)
	}
	if utf8.RuneCountInString(out[0].Text) != wallReportTextCap || !strings.HasSuffix(out[0].Text, "…") {
		t.Fatalf("excerpt %d %q", utf8.RuneCountInString(out[0].Text), out[0].Text[len(out[0].Text)-8:])
	}
}

// TestReportStateIsModeratorOnly checks that a member does not receive the
// decrypted posts, and that a moderator only receives the communities they run.
func TestReportStateIsModeratorOnly(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.Communities = []CommunityConfig{{ID: "c1", Name: "Famille"}, {ID: "c2", Name: "Autre"}}
	c.wallReports = map[string][]wallReport{
		"c1": {{Peer: "peer-1", At: 10, TS: 42, Text: "secret", Author: "aaaaaaaaaaaaaaaa", Name: "Ada"}},
		"c2": {{Peer: "peer-2", At: 11, TS: 43, Text: "aussi"}},
	}
	c.creatorOf["c1"] = true
	if got := c.reportState(); len(got) != 0 {
		t.Fatalf("member saw reports: %+v", got)
	}
	c.moderator = true
	got := c.reportState()
	if len(got) != 1 || got[0]["peer"] != "peer-1" || got[0]["text"] != "secret" || got[0]["community"] != "Famille" || got[0]["ts"] != int64(42) || got[0]["author"] != "aaaaaaaaaaaaaaaa" || got[0]["name"] != "Ada" {
		t.Fatalf("moderator list: %+v", got)
	}
}
