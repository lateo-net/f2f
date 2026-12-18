package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"f2f/internal/index"
	"f2f/internal/protocol"
)

// wallQueueCap is how many unpublished wall operations one community keeps.
// A longer local history is copied in batches so one replay cannot sit in RAM unbounded.
const wallQueueCap = 100

// wallConflictTries is how often one job is resent after the chain tip moved.
const wallConflictTries = 4

// wallJob is one signed append or drop waiting to be sent.
// Plain is the JSON that will be encrypted. It is nil for a drop.
// Rev is the local wall revision this job belongs to.
type wallJob struct {
	Kind  string
	Plain []byte
	Hash  string
	Rev   uint64
}

// wallDownload is the unsigned GET /v1/wall body.
// Legacy is the old single ciphertext. Records are the append-only chain.
type wallDownload struct {
	Tip     string `json:"tip"`
	Legacy  string `json:"legacy"`
	Records []struct {
		Hash   string `json:"hash"`
		PeerID string `json:"peer_id"`
		Prev   string `json:"prev"`
		Kind   string `json:"kind"`
		Body   string `json:"body"`
	} `json:"records"`
}

// enqueueWallJob appends one operation. The caller holds c.mu.
// At the cap, the job is left unqueued so the caller can retry on a later sync.
func (c *Client) enqueueWallJob(id string, job wallJob) bool {
	if c.wallQueue == nil {
		c.wallQueue = map[string][]wallJob{}
	}
	if len(c.wallQueue[id]) >= wallQueueCap {
		return false
	}
	c.wallQueue[id] = append(c.wallQueue[id], job)
	return true
}

// pushWall sends the queued wall operations for one community, in order.
// An empty queue returns without touching the sync dot.
// Presence runs first, without c.mu, because a write is refused until this key is present.
func (c *Client) pushWall(communityID, secret string) {
	if communityID == "" || secret == "" {
		return
	}
	c.sendAllPresence()
	c.wallFlush.Lock()
	defer c.wallFlush.Unlock()
	c.mu.RLock()
	n := len(c.wallQueue[communityID])
	server := c.config.ServerURL
	c.mu.RUnlock()
	if n == 0 || server == "" {
		return
	}
	rev := c.beginWallPush(communityID)
	defer c.endWallPush(communityID)
	conflicts := 0
	var lastRev uint64
	var lastTip string
	sent := false
	failed := false
	for !failed {
		c.mu.Lock()
		q := c.wallQueue[communityID]
		if len(q) == 0 {
			c.mu.Unlock()
			break
		}
		job := q[0]
		prev := ""
		if c.wallTip != nil {
			prev = c.wallTip[communityID]
		}
		c.mu.Unlock()
		action, tip, hash := c.sendWallJob(server, communityID, secret, prev, job)
		switch action {
		case "ok":
			conflicts = 0
			c.mu.Lock()
			if c.wallTip == nil {
				c.wallTip = map[string]string{}
			}
			c.wallTip[communityID] = tip
			if len(c.wallQueue[communityID]) > 0 {
				c.wallQueue[communityID] = c.wallQueue[communityID][1:]
			}
			if job.Kind == "msg" {
				c.noteWallRec(communityID, job.Plain, hash)
			}
			c.mu.Unlock()
			if job.Kind == "msg" {
				c.saveWall(communityID)
			}
			lastRev = job.Rev
			lastTip = tip
			sent = true
		case "retry":
			c.mu.Lock()
			if c.wallTip == nil {
				c.wallTip = map[string]string{}
			}
			c.wallTip[communityID] = tip
			c.mu.Unlock()
			conflicts++
			if conflicts > wallConflictTries {
				failed = true
				log.Printf("wall push %s failed", wallShort(communityID))
			}
		case "drop":
			conflicts = 0
			c.mu.Lock()
			if len(c.wallQueue[communityID]) > 0 {
				c.wallQueue[communityID] = c.wallQueue[communityID][1:]
			}
			c.mu.Unlock()
			log.Printf("wall push %s dropped", wallShort(communityID))
		default:
			failed = true
			log.Printf("wall push %s failed", wallShort(communityID))
		}
	}
	if !sent || failed {
		c.finishWallExchange(communityID, rev, [32]byte{}, false)
		return
	}
	// The dot turns green only when a later download hashes this same tip.
	sum := sha256.Sum256([]byte(lastTip))
	c.finishWallExchange(communityID, lastRev, sum, true)
	time.AfterFunc(wallConfirmDelay, func() {
		c.syncWall(communityID, secret, 0)
	})
}

// sendWallJob posts one append or drop. action is ok, retry, drop, or stop.
// The ciphertext and the message text are not logged.
func (c *Client) sendWallJob(server, cid, secret, prev string, job wallJob) (action, tip, hash string) {
	var payload []byte
	body := map[string]any{
		"community_id": cid,
		"peer_id":      c.identity.ID,
		"kind":         job.Kind,
		"public_key":   base64.StdEncoding.EncodeToString(c.identity.PublicKey),
	}
	if job.Kind == "drop" {
		payload = protocol.WallDropPayload(job.Hash)
		body["hash"] = job.Hash
	} else {
		blob, err := index.EncryptWall(secret, json.RawMessage(job.Plain))
		if err != nil {
			return "drop", "", ""
		}
		b64 := base64.StdEncoding.EncodeToString(blob)
		payload = protocol.WallAppendPayload(prev, job.Kind, b64)
		body["prev"] = prev
		body["body"] = b64
	}
	ts := time.Now().Unix()
	sig := c.identity.Sign(cid, c.identity.ID, ts, payload)
	body["timestamp"] = ts
	body["signature"] = base64.StdEncoding.EncodeToString(sig)
	jb, err := json.Marshal(body)
	if err != nil {
		return "drop", "", ""
	}
	resp, err := httpClient.Post(server+"/v1/wall", "application/json", bytes.NewReader(jb))
	if err != nil || resp == nil {
		return "stop", "", ""
	}
	defer resp.Body.Close()
	buf, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	text := string(buf)
	switch resp.StatusCode {
	case http.StatusOK:
		var out struct {
			Hash string `json:"hash"`
			Tip  string `json:"tip"`
		}
		if json.Unmarshal(buf, &out) != nil {
			return "stop", "", ""
		}
		return "ok", out.Tip, out.Hash
	case http.StatusConflict:
		tip, ok := strings.CutPrefix(text, "conflict\n")
		if !ok {
			return "stop", "", ""
		}
		return "retry", strings.TrimSpace(tip), ""
	case http.StatusTooManyRequests, http.StatusUnauthorized:
		return "stop", "", ""
	case http.StatusRequestEntityTooLarge:
		if strings.Contains(text, "wall full") {
			return "stop", "", ""
		}
		return "drop", "", ""
	case http.StatusForbidden:
		if strings.Contains(text, "not a member") || strings.Contains(text, "banned") || strings.Contains(text, "full") {
			return "stop", "", ""
		}
		return "drop", "", ""
	case http.StatusBadRequest, http.StatusNotFound:
		return "drop", "", ""
	default:
		return "stop", "", ""
	}
}

// noteWallRec stores the server hash on the local post this job created.
// The caller holds c.mu. Pending stays set until a download replaces the line.
func (c *Client) noteWallRec(id string, plain []byte, hash string) {
	if hash == "" {
		return
	}
	var m ChatMsg
	if json.Unmarshal(plain, &m) != nil {
		return
	}
	for i := range c.wall[id] {
		if c.wall[id][i].From == c.identity.ID && c.wall[id][i].TS == m.TS && c.wall[id][i].Rec == "" {
			c.wall[id][i].Rec = hash
			return
		}
	}
}

// absorbWall folds the server chain onto the screen.
// A pending local line whose author and time are absent from that fold is kept.
// When the legacy blob is empty, this client's own unsent lines are queued once,
// in batches, so a lost server copy can be rebuilt without a second copy of lines
// the chain already has.
func (c *Client) absorbWall(communityID, secret string, offset int, out wallDownload) {
	var legacy []ChatMsg
	if out.Legacy != "" {
		blob, err := base64.StdEncoding.DecodeString(out.Legacy)
		if err == nil && len(blob) > 0 && index.DecryptWall(secret, blob, &legacy) != nil {
			log.Printf("wall legacy unreadable %s", wallShort(communityID))
			legacy = nil
		}
	}
	c.mu.RLock()
	moderator := ""
	if c.wallAuthor != nil {
		moderator = c.wallAuthor[communityID]
	}
	c.mu.RUnlock()
	folded := foldWallChain(secret, moderator, legacy, out.Records)
	present := map[string]bool{}
	for _, m := range folded {
		present[wallFoldKey(m.From, m.TS)] = true
	}
	c.mu.Lock()
	if c.wallTip == nil {
		c.wallTip = map[string]string{}
	}
	c.wallTip[communityID] = out.Tip
	seeded := c.seedWallQueue(communityID, present, out.Legacy == "")
	c.mu.Unlock()
	if seeded {
		c.saveWall(communityID)
		c.pushWall(communityID, secret)
		return
	}
	sum := sha256.Sum256([]byte(out.Tip))
	c.mu.Lock()
	if !c.keepServerWall(communityID, sum) {
		c.mu.Unlock()
		return
	}
	if c.wallSum == nil {
		c.wallSum = map[string][32]byte{}
	}
	prev, seen := c.wallSum[communityID]
	if seen && prev != sum {
		log.Printf("wall changed %s: downloading again", wallShort(communityID))
	}
	c.wallSum[communityID] = sum
	merged := mergeWallView(folded, c.wall[communityID], c.identity.ID, out.Legacy == "")
	cleanWallMessages(merged)
	if c.wallModOnly != nil && c.wallModOnly[communityID] {
		author := ""
		if c.wallAuthor != nil {
			author = c.wallAuthor[communityID]
		}
		merged = keepModeratorPosts(c.wall[communityID], merged, author)
	}
	next, more := wallWindow(merged, c.wall[communityID], offset)
	c.wall[communityID] = next
	if c.wallHasOlder == nil {
		c.wallHasOlder = map[string]bool{}
	}
	if more {
		c.wallHasOlder[communityID] = true
	} else {
		delete(c.wallHasOlder, communityID)
	}
	c.alignWallServer(communityID)
	c.mu.Unlock()
	c.saveWall(communityID)
}

// seedWallQueue queues this client's own lines that the chain does not have yet.
// The caller holds c.mu. present keys are from+time already in the fold.
// rebuild is set when the server has no legacy blob: older local lines are copied
// until the queue has held them all. A pending post is queued either way.
// The seeded flag is set only when that historical copy is finished and the
// queue was not full, so the next sync can take another batch.
func (c *Client) seedWallQueue(id string, present map[string]bool, rebuild bool) bool {
	if c.wallQueue == nil {
		c.wallQueue = map[string][]wallJob{}
	}
	finished := c.wallSeeded != nil && c.wallSeeded[id]
	queued := map[string]bool{}
	for _, job := range c.wallQueue[id] {
		if job.Kind != "msg" {
			continue
		}
		var m ChatMsg
		if json.Unmarshal(job.Plain, &m) == nil {
			queued[wallFoldKey(c.identity.ID, m.TS)] = true
		}
	}
	start := len(c.wallQueue[id])
	added := false
	blocked := false
	for i := range c.wall[id] {
		m := c.wall[id][i]
		if m.From != c.identity.ID || m.Rec != "" {
			continue
		}
		key := wallFoldKey(m.From, m.TS)
		if present[key] || queued[key] {
			continue
		}
		// A line that is not pending is older history. Copy it only while the
		// legacy blob is empty and this community has not finished that copy.
		// A pending post is queued even after that, so a full queue can drain
		// and pick the post up on the next sync.
		if !m.Pending && (!rebuild || finished) {
			continue
		}
		c.wall[id][i].Pending = true
		if len(c.wallQueue[id]) >= wallQueueCap {
			blocked = true
			continue
		}
		plain, err := json.Marshal(ChatMsg{
			From: m.From, Name: m.Name, Text: m.Text, TS: m.TS, PM: m.PM,
			Reactions: m.Reactions, Reported: m.Reported, Reports: m.Reports,
		})
		if err != nil {
			continue
		}
		c.wallQueue[id] = append(c.wallQueue[id], wallJob{Kind: "msg", Plain: plain})
		queued[key] = true
		added = true
	}
	if added {
		c.bumpWallRev(id)
		rev := c.wallRev[id]
		for i := start; i < len(c.wallQueue[id]); i++ {
			if c.wallQueue[id][i].Rev == 0 {
				c.wallQueue[id][i].Rev = rev
			}
		}
	}
	if rebuild && !blocked {
		if c.wallSeeded == nil {
			c.wallSeeded = map[string]bool{}
		}
		c.wallSeeded[id] = true
	}
	return added
}

// foldWallChain replays legacy messages and then each visible record.
// A message record's author is the signing key, not the name inside the ciphertext.
// Reports from the same key count once per replay. A delete applies only when
// the signer wrote the message or is the moderator.
func foldWallChain(secret, moderator string, legacy []ChatMsg, recs []struct {
	Hash   string `json:"hash"`
	PeerID string `json:"peer_id"`
	Prev   string `json:"prev"`
	Kind   string `json:"kind"`
	Body   string `json:"body"`
}) []ChatMsg {
	msgs := append([]ChatMsg(nil), legacy...)
	reported := map[int64]map[string]bool{}
	for _, rec := range recs {
		raw, err := base64.StdEncoding.DecodeString(rec.Body)
		if err != nil || len(raw) == 0 {
			continue
		}
		switch rec.Kind {
		case "msg":
			var m ChatMsg
			if index.DecryptWall(secret, raw, &m) != nil {
				continue
			}
			m.From = rec.PeerID
			m.Pending = false
			m.Rec = rec.Hash
			if i := wallMsgAt(msgs, m.From, m.TS); i >= 0 {
				msgs[i] = m
			} else {
				msgs = append(msgs, m)
			}
		case "react":
			var op struct {
				TS   int64  `json:"ts"`
				Name string `json:"name"`
				On   bool   `json:"on"`
			}
			if index.DecryptWall(secret, raw, &op) != nil {
				continue
			}
			msgs = applyWallReact(msgs, op.TS, rec.PeerID, op.Name, op.On)
		case "report":
			var op struct {
				TS int64 `json:"ts"`
			}
			if index.DecryptWall(secret, raw, &op) != nil {
				continue
			}
			if reported[op.TS] == nil {
				reported[op.TS] = map[string]bool{}
			}
			if reported[op.TS][rec.PeerID] {
				continue
			}
			reported[op.TS][rec.PeerID] = true
			for i := range msgs {
				if msgs[i].TS == op.TS {
					msgs[i].Reports++
					break
				}
			}
		case "delete":
			var op struct {
				TS int64 `json:"ts"`
			}
			if index.DecryptWall(secret, raw, &op) != nil {
				continue
			}
			kept := make([]ChatMsg, 0, len(msgs))
			for _, m := range msgs {
				if m.TS == op.TS && (rec.PeerID == m.From || (moderator != "" && rec.PeerID == moderator)) {
					continue
				}
				kept = append(kept, m)
			}
			msgs = kept
		}
	}
	cleanWallMessages(msgs)
	return msgs
}

// applyWallReact removes this peer from every emoji on the post, then adds
// them when on is set. Replaying the log therefore lands on the same counts.
func applyWallReact(msgs []ChatMsg, ts int64, peer, name string, on bool) []ChatMsg {
	for i := range msgs {
		if msgs[i].TS != ts {
			continue
		}
		next := map[string][]string{}
		for emoji, peers := range msgs[i].Reactions {
			var kept []string
			for _, id := range peers {
				if id != peer {
					kept = append(kept, id)
				}
			}
			if len(kept) > 0 {
				next[emoji] = kept
			}
		}
		if on {
			next[name] = append(next[name], peer)
		}
		msgs[i].Reactions = cleanReactions(next)
	}
	return msgs
}

// mergeWallView keeps the folded chain and the local lines the chain does not show yet.
// keepUnsent also keeps this client's own posts that were never appended, so a
// download does not erase a history the server has not stored.
func mergeWallView(folded, local []ChatMsg, self string, keepUnsent bool) []ChatMsg {
	seen := map[string]bool{}
	for _, m := range folded {
		seen[wallFoldKey(m.From, m.TS)] = true
	}
	out := append([]ChatMsg(nil), folded...)
	for _, m := range local {
		key := wallFoldKey(m.From, m.TS)
		if seen[key] {
			continue
		}
		if m.Pending || (keepUnsent && m.From == self && m.Rec == "") {
			m.Pending = true
			out = append(out, m)
			seen[key] = true
		}
	}
	return out
}

// wallMsgAt finds a post by author and timestamp, or -1.
func wallMsgAt(msgs []ChatMsg, from string, ts int64) int {
	for i := range msgs {
		if msgs[i].From == from && msgs[i].TS == ts {
			return i
		}
	}
	return -1
}

// wallShort keeps a log line to the first eight characters of a community id.
func wallShort(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// wallFoldKey identifies a post across a replay. The text is not part of it:
// a later record from the same author and time replaces the line.
func wallFoldKey(from string, ts int64) string {
	return from + "\x00" + strconv.FormatInt(ts, 10)
}
