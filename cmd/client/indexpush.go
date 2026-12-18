package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"sort"
	"time"

	"f2f/internal/files"
)

// indexPushRecord is the last index this client successfully gave one community.
// Hash is the fingerprint of the published names, not the ciphertext: encryption
// uses a fresh nonce, so the blob changes even when the names do not.
type indexPushRecord struct {
	Hash string `json:"hash"`
	At   int64  `json:"at"`
}

// indexFingerprint is a stable digest of the names that would be encrypted.
// Order and the local path do not matter: the path is removed before upload.
func indexFingerprint(metas []files.FileMeta) string {
	cp := append([]files.FileMeta(nil), metas...)
	sort.Slice(cp, func(i, j int) bool {
		if cp[i].Name != cp[j].Name {
			return cp[i].Name < cp[j].Name
		}
		if cp[i].Hash != cp[j].Hash {
			return cp[i].Hash < cp[j].Hash
		}
		if cp[i].Size != cp[j].Size {
			return cp[i].Size < cp[j].Size
		}
		return cp[i].Mtime < cp[j].Mtime
	})
	h := sha256.New()
	for _, m := range cp {
		fmt.Fprintf(h, "%s\n%s\n%s\n%d %d\n", m.Name, m.Hash, m.Community, m.Size, m.Mtime)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// indexRefreshGap is the shortest pause between two uploads of an index the
// server already has and wants renewed. The server keeps asking through the
// whole lead, every few seconds. One answer per eight minutes is enough.
const indexRefreshGap = 8 * time.Minute

// indexMissingRefreshGap is the shortest pause between two uploads started
// because the server has no index for this client. Those asks last eight
// minutes and return at most every eight hours, so the client answers once
// per cycle.
const indexMissingRefreshGap = 8 * time.Hour

// indexRefreshWait is how long this client ignores a repeated ask of one kind.
// kind "2" is a missing index. Anything else, including "1", is a renewal.
func indexRefreshWait(kind string) time.Duration {
	if kind == "2" {
		return indexMissingRefreshGap
	}
	return indexRefreshGap
}

// noteIndexRefresh uploads one community because the server asked.
// kind is the header value, "1" or "2". The gap is recorded before the upload
// starts, including when that upload is later refused, so the heartbeats that
// repeat the same ask cannot turn it into a loop. Each kind has its own clock.
// Presence was just accepted on the heartbeat, so this send does not announce it again.
func (c *Client) noteIndexRefresh(cid, kind string) {
	if cid == "" || (kind != "1" && kind != "2") {
		return
	}
	key := cid + "|" + kind
	wait := indexRefreshWait(kind)
	c.indexPushMu.Lock()
	if c.indexRefreshAt == nil {
		c.indexRefreshAt = map[string]time.Time{}
	}
	if last, ok := c.indexRefreshAt[key]; ok && time.Since(last) < wait {
		c.indexPushMu.Unlock()
		return
	}
	c.indexRefreshAt[key] = time.Now()
	c.indexPushMu.Unlock()
	log.Printf("index refresh requested for %s", shortID(cid))
	go c.pushIndexesFrom(true, cid, nil)
}

// indexPushDue reports whether this fingerprint still has to be uploaded.
// An empty record, or a record of a different list, is due. The same list is
// not due: a later call skips it, and a startup skips it only when the server
// still holds that accepted copy. A held older copy does not clear the due bit.
func indexPushDue(prev indexPushRecord, sum string) bool {
	return prev.Hash == "" || prev.Hash != sum
}

// readIndexPush loads the fingerprints of indexes already accepted by the server.
// A missing or unreadable file means every community is due, so a first start still uploads.
func (c *Client) readIndexPush() map[string]indexPushRecord {
	c.indexPushMu.Lock()
	defer c.indexPushMu.Unlock()
	b, err := os.ReadFile(statePath("f2f-index-push.json"))
	if err != nil {
		return map[string]indexPushRecord{}
	}
	var rec map[string]indexPushRecord
	if json.Unmarshal(b, &rec) != nil || rec == nil {
		return map[string]indexPushRecord{}
	}
	return rec
}

// markIndexPushed remembers a fingerprint after the server accepted that upload.
// The write is local only. It does not contain file names.
func (c *Client) markIndexPushed(cid, sum string) {
	if cid == "" || sum == "" {
		return
	}
	c.indexPushMu.Lock()
	defer c.indexPushMu.Unlock()
	rec := map[string]indexPushRecord{}
	b, err := os.ReadFile(statePath("f2f-index-push.json"))
	if err == nil {
		_ = json.Unmarshal(b, &rec)
	}
	if rec == nil {
		rec = map[string]indexPushRecord{}
	}
	rec[cid] = indexPushRecord{Hash: sum, At: time.Now().Unix()}
	out, err := json.Marshal(rec)
	if err != nil {
		return
	}
	if err := os.WriteFile(statePath("f2f-index-push.json"), out, 0600); err != nil {
		log.Printf("save index push: %v", err)
	}
}
