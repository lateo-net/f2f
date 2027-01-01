package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"sort"
	"sync"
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
// whole lead, every few seconds. One answer per X minutes is enough.
const indexRefreshGap = 8 * time.Minute

// indexMissingRefreshGap is the shortest pause between two uploads started
// because the server has no index for this client. Those asks last X
// minutes and return at most every X hours, so the client answers once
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
func (c *Client) noteIndexRefresh(server string, generation uint64, cid, kind string) {
	if cid == "" || (kind != "1" && kind != "2") || !c.filesAllowed() {
		return
	}
	// The throttle belongs to one server/configuration snapshot. A receipt or
	// request from another server must never suppress the initial upload there.
	key := fmt.Sprintf("%d\x00%s\x00%s\x00%s", generation, server, cid, kind)
	wait := indexRefreshWait(kind)
	c.mu.Lock()
	if c.indexRefreshAt == nil {
		c.indexRefreshAt = map[string]time.Time{}
	}
	if last, ok := c.indexRefreshAt[key]; ok && time.Since(last) < wait {
		c.mu.Unlock()
		return
	}
	c.indexRefreshAt[key] = time.Now()
	c.mu.Unlock()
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

// indexPushKey namespaces a receipt by server as well as community. Legacy
// community-only records are deliberately not used for suppression.
func indexPushKey(server, cid string) string {
	return server + "\x00" + cid
}

// writeIndexPushRecordLocked updates the local receipt file. The caller holds
// indexPushMu; the record contains fingerprints, not file names.
func (c *Client) writeIndexPushRecordLocked(key, sum string) {
	rec := map[string]indexPushRecord{}
	b, err := os.ReadFile(statePath("f2f-index-push.json"))
	if err == nil {
		_ = json.Unmarshal(b, &rec)
	}
	if rec == nil {
		rec = map[string]indexPushRecord{}
	}
	rec[key] = indexPushRecord{Hash: sum, At: time.Now().Unix()}
	out, err := json.Marshal(rec)
	if err != nil {
		return
	}
	if err := os.WriteFile(statePath("f2f-index-push.json"), out, 0600); err != nil {
		log.Printf("save index push: %v", err)
	}
}

// markIndexPushed remembers a fingerprint for the currently configured server.
// It is retained for local callers and tests; asynchronous uploads use the
// configuration-checked variant below.
func (c *Client) markIndexPushed(cid, sum string) {
	if cid == "" || sum == "" {
		return
	}
	c.mu.RLock()
	server := c.config.ServerURL
	c.mu.RUnlock()
	c.markIndexPushedForServer(server, cid, sum)
}

// markIndexPushedForServer records a fingerprint for one explicit server.
func (c *Client) markIndexPushedForServer(server, cid, sum string) {
	if cid == "" || sum == "" {
		return
	}
	c.indexPushMu.Lock()
	defer c.indexPushMu.Unlock()
	c.writeIndexPushRecordLocked(indexPushKey(server, cid), sum)
}

// reserveIndexPost allocates the sequence number and per-community lock for a
// new index POST. A newer reservation invalidates every older POST.
func (c *Client) reserveIndexPost(cid string) (uint64, *sync.Mutex) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.indexPostSeq == nil {
		c.indexPostSeq = make(map[string]uint64)
	}
	if c.indexPostLocks == nil {
		c.indexPostLocks = make(map[string]*sync.Mutex)
	}
	seq := c.indexPostSeq[cid] + 1
	c.indexPostSeq[cid] = seq
	lock := c.indexPostLocks[cid]
	if lock == nil {
		lock = &sync.Mutex{}
		c.indexPostLocks[cid] = lock
	}
	return seq, lock
}

// indexPostCurrentLocked reports whether a POST still owns the newest sequence
// and the exact server/community snapshot that scheduled it. The caller holds c.mu.
func (c *Client) indexPostCurrentLocked(comm CommunityConfig, comms []CommunityConfig, server string, generation, seq uint64) bool {
	current, joined := c.communityByID(comm.ID)
	return joined && current == comm && c.indexPostSeq[comm.ID] == seq &&
		c.communitySnapshotCurrentLocked(comms, server, generation)
}

// markIndexPushedForConfig records a successful POST only while its sequence
// and complete configuration snapshot are still current. The per-community POST
// lock is already held by the caller, so a newer POST cannot overtake the write.
func (c *Client) markIndexPushedForConfig(comm CommunityConfig, comms []CommunityConfig, server string, generation, seq uint64, sum string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.indexPostCurrentLocked(comm, comms, server, generation, seq) {
		return
	}
	c.indexPushMu.Lock()
	defer c.indexPushMu.Unlock()
	c.writeIndexPushRecordLocked(indexPushKey(server, comm.ID), sum)
}
