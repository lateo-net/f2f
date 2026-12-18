package main

import (
	"encoding/base64"
	"encoding/json"
	"testing"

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
		page.Records = append(page.Records, struct {
			Hash   string `json:"hash"`
			PeerID string `json:"peer_id"`
			Prev   string `json:"prev"`
			Kind   string `json:"kind"`
			Body   string `json:"body"`
		}{Hash: kind + peer, PeerID: peer, Kind: kind, Body: base64.StdEncoding.EncodeToString(blob)})
	}
	add(author, "msg", msgBlob)
	add(other, "react", onBlob)
	add(other, "react", onBlob)
	add(other, "report", reportBlob)
	add(other, "report", reportBlob)
	add(author, "report", reportBlob)
	add(other, "delete", deleteBlob)
	got := foldWallChain(secret, mod, nil, page.Records)
	if len(got) != 1 || got[0].From != author || got[0].Name != "Ada" || got[0].Text != "salut" {
		t.Fatalf("message: %+v", got)
	}
	if len(got[0].Reactions["ok"]) != 1 || got[0].Reactions["ok"][0] != other {
		t.Fatalf("reactions: %+v", got[0].Reactions)
	}
	if got[0].Reports != 2 {
		t.Fatalf("reports counted %d", got[0].Reports)
	}
	add(mod, "delete", deleteBlob)
	got = foldWallChain(secret, mod, nil, page.Records)
	if len(got) != 0 {
		t.Fatalf("moderator delete left %+v", got)
	}
	local := []ChatMsg{{From: "peer", Text: "live", TS: 3, Pending: true}}
	merged := mergeWallView([]ChatMsg{{From: author, Text: "salut", TS: 10}}, local, author, false)
	if len(merged) != 2 || !merged[1].Pending || merged[1].Text != "live" {
		t.Fatalf("pending: %+v", merged)
	}
	enc, _ := json.Marshal(merged)
	if !json.Valid(enc) {
		t.Fatal("merge is not json")
	}
}
