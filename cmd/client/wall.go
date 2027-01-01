package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"f2f/internal/client"
	"f2f/internal/imageutil"
	"f2f/internal/session"
)

// maxSanitizedBytes limits one displayed line. The cut is by bytes.
const maxSanitizedBytes = 2048

// maxLocalWallMessages is how many wall lines this client keeps.
// The server chain is the durable record; this slice is the local view.
const maxLocalWallMessages = 2048

// sanitize drops control characters and cuts a line at maxSanitizedBytes.
func sanitize(text string) string {
	var b strings.Builder
	for _, r := range text {
		if r == '\n' || r == '\r' || r == '\t' || (r >= 32 && r != 127) {
			b.WriteRune(r)
		}
	}
	s := b.String()
	if len(s) > maxSanitizedBytes {
		s = s[:maxSanitizedBytes]
	}
	return strings.TrimSpace(s)
}

// handleWall ignores the text of a wall frame received from a peer.
// The frame does not name the community of the post. An older client sends
// every community's posts on every open link, so storing that text would
// place another community's message on this session's wall. The encrypted
// server chain is the copy this client displays.
func (c *Client) handleWall(from, communityID string, raw []byte) {
}

// lockWallEdit serializes one local wall edit with uploads and community leave.
// It also rejects an edit for a community that is no longer joined. The caller
// must release wallFlush when the operation finishes.
func (c *Client) lockWallEdit(communityID string) error {
	c.wallFlush.Lock()
	c.mu.RLock()
	_, joined := c.communityByID(communityID)
	c.mu.RUnlock()
	if !joined {
		c.wallFlush.Unlock()
		return fmt.Errorf("communauté inconnue")
	}
	return nil
}

// postWall stores a wall message, sends it to connected peers, and pushes the encrypted wall.
func (c *Client) postWall(communityID, text string) error {
	if err := c.lockWallEdit(communityID); err != nil {
		return err
	}
	defer c.wallFlush.Unlock()
	return c.postWallHeld(communityID, text)
}

// postWallForConfig publishes a wall line only if the community configuration
// that requested it is still current. The generation check is made after the
// wall edit lock is acquired, so leave cannot interleave with the publication.
func (c *Client) postWallForConfig(comm CommunityConfig, server string, generation uint64, text string) error {
	if err := c.lockWallEdit(comm.ID); err != nil {
		return err
	}
	defer c.wallFlush.Unlock()
	c.mu.RLock()
	current := c.communityRequestCurrentLocked(comm, server, generation)
	c.mu.RUnlock()
	if !current {
		return fmt.Errorf("community configuration changed")
	}
	return c.postWallHeld(comm.ID, text)
}

// postWallHeld is postWall with wallFlush already held by the caller.
func (c *Client) postWallHeld(communityID, text string) error {
	text = imageutil.SanitizeMessage(text)
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("message vide")
	}
	if c.memberWallBlocked(communityID) {
		if c.isWallBanned(communityID) {
			return fmt.Errorf("wall_banned")
		}
		return fmt.Errorf("mur réservé au modérateur")
	}
	wire := []byte("WALL " + text)
	c.mu.RLock()
	direct, relayPeers := c.wallNoticePeers(communityID)
	conns := make(map[string]*session.SecureConn, len(direct))
	for _, peer := range direct {
		if sec := c.conns[peer]; sec != nil {
			conns[peer] = sec
		}
	}
	relaySecret := ""
	nick := ""
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			relaySecret = comm.Secret
			break
		}
	}
	nick = c.config.Nickname
	server := c.config.ServerURL
	c.mu.RUnlock()

	for peer, sec := range conns {
		if err := c.writeDirectMessage(peer, communityID, sec, wire); err != nil {
			log.Printf("send wall to %s: %v", shortID(peer), err)
		}
	}
	for _, peer := range relayPeers {
		if !c.peerCurrentlyAdmitted(peer, communityID) || !c.serverWorkAllowed() {
			continue
		}
		if err := client.RelayMessage(server, communityID, relaySecret, peer, string(wire), c.identity); err != nil {
			log.Printf("relay wall to %s: %v", shortID(peer), err)
		}
	}

	// store locally too. The queue is filled before return so a following
	// synchronous pushWall (leave, transfer) waits for this notice.
	c.mu.Lock()
	msg := wallWireMessage(c.identity.ID, text, nick, time.Now().Unix())
	msg.Pending = true
	c.wall[communityID] = append(c.wall[communityID], msg)
	if len(c.wall[communityID]) > maxLocalWallMessages {
		c.wall[communityID] = c.wall[communityID][len(c.wall[communityID])-maxLocalWallMessages:]
	}
	c.bumpWallRev(communityID)
	plain, _ := json.Marshal(wallWireMessage(msg.From, msg.Text, msg.Name, msg.TS))
	c.enqueueWallJob(communityID, wallJob{Kind: "msg", Plain: plain, Rev: c.wallRev[communityID]})
	c.mu.Unlock()
	c.saveWall(communityID)
	// relaySecret was captured under c.mu with the other send parameters. Do
	// not reread the community configuration after releasing the lock: leaving
	// or joining a community concurrently must not race this publication.
	if relaySecret != "" {
		go c.pushWall(communityID, relaySecret)
	}
	return nil
}

// wallNoticePeers lists the members that may receive a wall notice for communityID.
// A direct link opened for another community is left out: that session would
// otherwise carry this post onto the other community's wall. The caller holds c.mu.
func (c *Client) wallNoticePeers(communityID string) (direct, relay []string) {
	members := map[string]bool{}
	for _, peer := range c.peers[communityID] {
		if peer.PeerID != "" && peer.PeerID != c.identity.ID {
			members[peer.PeerID] = true
		}
	}
	for peer := range members {
		if c.directConnForCommunityLocked(peer, communityID) != nil {
			direct = append(direct, peer)
			continue
		}
		if c.relayModeFor(peer, communityID) {
			relay = append(relay, peer)
		}
	}
	return direct, relay
}

// wallPath is the local file of one community wall.
func (c *Client) wallPath(communityID string) string {
	return filepath.Join(statePath("walls"), communityID+".json")
}

// setWallLoading marks a community whose wall is being fetched from the server.
func (c *Client) setWallLoading(communityID string, on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wallLoading == nil {
		c.wallLoading = map[string]bool{}
	}
	if on {
		c.wallLoading[communityID] = true
		return
	}
	delete(c.wallLoading, communityID)
}

// syncWall downloads the wall chain. The loading flag stays set until the
// request finishes, including when the server has nothing stored yet.
// A line is written only when the tip hash differs from the previous copy.
// Pending local posts are flushed first, so a queue left by a refused write
// is tried again after presence. It returns false when the download did not succeed.
func (c *Client) syncWall(communityID, secret string, offset int) bool {
	c.mu.RLock()
	comm, joined := c.communityByID(communityID)
	server := c.config.ServerURL
	generation := c.configGeneration
	c.mu.RUnlock()
	if !joined || comm.Secret != secret {
		return false
	}
	return c.syncWallForConfig(comm, server, generation, offset)
}

// syncWallForConfig downloads one wall only while its original server and
// community configuration are current. Leave serializes with wallSyncMu; the
// generation check also covers an identical leave/rejoin or a server change.
func (c *Client) syncWallForConfig(comm CommunityConfig, server string, generation uint64, offset int) bool {
	if !c.serverWorkAllowed() {
		return false
	}
	communityID := comm.ID
	secret := comm.Secret
	// Leave takes wallSyncMu before wallFlush. Holding the download lock here
	// makes the configuration check valid through the request and local fold.
	c.wallSyncMu.Lock()
	defer c.wallSyncMu.Unlock()
	c.mu.RLock()
	current := c.communityRequestCurrentLocked(comm, server, generation)
	c.mu.RUnlock()
	if !current {
		return false
	}
	c.setWallLoading(communityID, true)
	defer c.setWallLoading(communityID, false)
	if secret != "" {
		c.pushWall(communityID, secret)
	}
	st, err := client.SignStampWithCommunity(communityID, "wall-read", c.identity, secret)
	if err != nil {
		c.noteWallMiss(communityID, offset)
		return false
	}
	out, err := c.fetchWallChain(server, communityID, st)
	if err != nil {
		c.noteWallMiss(communityID, offset)
		return false
	}
	c.mu.RLock()
	current = c.communityRequestCurrentLocked(comm, server, generation)
	c.mu.RUnlock()
	if !current {
		return false
	}
	c.absorbWallHeld(communityID, secret, offset, out)
	return true
}

// wallServerPage is how many chain records one GET /v1/wall returns.
// The local window stays wallPageSize messages. The client concatenates
// server pages from record offset 0 before folding the chain.
const wallServerPage = 128

// fetchWallChain downloads every server page from record offset 0 and
// concatenates the records. The UI offset is the already-shown message
// count and is not a server record offset.
func (c *Client) fetchWallChain(server, communityID string, st client.Stamp) (wallDownload, error) {
	var all wallDownload
	plan := c.wallFetchPlan()
	var rawBytes int64
	for page := 0; page < plan.pages; page++ {
		query := url.Values{}
		query.Set("community_id", communityID)
		query.Set("peer_id", c.identity.ID)
		query.Set("timestamp", fmt.Sprintf("%d", st.Timestamp))
		query.Set("signature", st.Signature)
		query.Set("public_key", st.PublicKey)
		query.Set("community_signature", st.CommunitySignature)
		query.Set("offset", fmt.Sprintf("%d", page*wallServerPage))
		query.Set("limit", fmt.Sprintf("%d", wallServerPage))
		requestURL := strings.TrimRight(server, "/") + "/v1/wall?" + query.Encode()
		resp, err := wallHTTPClient.Get(requestURL)
		if err != nil {
			return wallDownload{}, err
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return wallDownload{}, fmt.Errorf("wall status %d", resp.StatusCode)
		}
		// One page cannot exceed the published chain, encoded as base64.
		body, err := io.ReadAll(io.LimitReader(resp.Body, plan.pageBytes+1))
		resp.Body.Close()
		if err != nil {
			return wallDownload{}, err
		}
		if int64(len(body)) > plan.pageBytes {
			return wallDownload{}, fmt.Errorf("wall page too large")
		}
		var out wallDownload
		if json.Unmarshal(body, &out) != nil {
			return wallDownload{}, fmt.Errorf("bad wall")
		}
		if page == 0 {
			all.Legacy = out.Legacy
			all.Tip = out.Tip
		}
		all.Records = append(all.Records, out.Records...)
		for _, rec := range out.Records {
			// Body is base64. The chain cap counts the decoded ciphertext.
			rawBytes += int64(base64.StdEncoding.DecodedLen(len(rec.Body)))
		}
		if out.Tip != "" {
			all.Tip = out.Tip
		}
		if len(all.Records) > plan.records || rawBytes > plan.chain {
			return wallDownload{}, fmt.Errorf("wall chain too large")
		}
		if len(out.Records) < wallServerPage {
			return all, nil
		}
	}
	return all, nil
}

// wallWindow picks the wall messages to show.
// offset 0 keeps the newest page, or the longer run already on screen after an older load.
// A positive offset is how many messages are already shown: one more page is added in front of them.
// hasOlder is true when messages remain before the returned slice.
func wallWindow(all, shown []ChatMsg, offset int) (next []ChatMsg, hasOlder bool) {
	keep := wallPageSize
	switch {
	case offset > 0:
		keep = offset + wallPageSize
	case len(shown) > keep:
		keep = len(shown)
	}
	if keep > len(all) {
		keep = len(all)
	}
	start := len(all) - keep
	return append([]ChatMsg(nil), all[start:]...), start > 0
}

// wallOlderState is the communities whose wall still has messages above the ones shown.
// The caller already holds c.mu. Only the true flags are returned.
func (c *Client) wallOlderState() map[string]bool {
	out := map[string]bool{}
	for id, on := range c.wallHasOlder {
		if on {
			out[id] = true
		}
	}
	return out
}

// reportWallMessage marks a wall message as reported by this member.
// The author of the message cannot report it. If the queue is full, the
// operation is refused without changing the visible message.
func (c *Client) reportWallMessage(communityID string, ts int64) error {
	if err := c.lockWallEdit(communityID); err != nil {
		return err
	}
	defer c.wallFlush.Unlock()
	c.mu.Lock()
	for i, m := range c.wall[communityID] {
		if m.TS != ts {
			continue
		}
		if m.From == c.identity.ID {
			c.mu.Unlock()
			return fmt.Errorf("tu ne peux pas signaler ton propre message")
		}
		plain, _ := json.Marshal(struct {
			TS int64 `json:"ts"`
		}{ts})
		rev := c.wallRev[communityID] + 1
		if !c.enqueueWallJob(communityID, wallJob{Kind: "report", Plain: plain, Rev: rev}) {
			c.mu.Unlock()
			return fmt.Errorf("file d'attente du mur pleine")
		}
		c.wall[communityID][i].Reported = true
		c.wall[communityID][i].Reports++
		c.bumpWallRev(communityID)
		break
	}
	c.mu.Unlock()
	c.saveWall(communityID)
	var secret string
	c.mu.RLock()
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			secret = comm.Secret
			break
		}
	}
	review := c.reviewReported
	c.mu.RUnlock()
	if secret != "" {
		c.pushWallHeld(communityID, secret)
	}
	// The server administrator decides whether a report is re-read.
	// The client only forwards the text, because the wall stored on the server is encrypted.
	if review && secret != "" {
		go c.botReviewReported(communityID, secret, ts)
	}
	return nil
}

// reportWarnedWall queues a bot-signed report for the post just published
// after a warn verdict. The moderator sees it in the report list once the
// chain is folded. A missing ticket, a left community, or a full queue
// leaves the published post unchanged.
func (c *Client) reportWarnedWall(comm CommunityConfig, server string, generation uint64, text, ticket string) {
	if ticket == "" || c.identity == nil {
		return
	}
	text = imageutil.SanitizeMessage(text)
	if err := c.lockWallEdit(comm.ID); err != nil {
		log.Printf("bot report %s: %v", shortID(comm.ID), err)
		return
	}
	defer c.wallFlush.Unlock()
	c.mu.Lock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		c.mu.Unlock()
		return
	}
	var ts int64
	msgs := c.wall[comm.ID]
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].From == c.identity.ID && msgs[i].Text == text {
			ts = msgs[i].TS
			break
		}
	}
	if ts == 0 {
		c.mu.Unlock()
		return
	}
	plain, _ := json.Marshal(struct {
		TS int64 `json:"ts"`
	}{ts})
	rev := c.wallRev[comm.ID] + 1
	queued := c.enqueueWallJob(comm.ID, wallJob{Kind: "report", Plain: plain, Rev: rev, Bot: true, Ticket: ticket})
	if queued {
		c.bumpWallRev(comm.ID)
	}
	secret := comm.Secret
	c.mu.Unlock()
	if !queued {
		log.Printf("bot report %s: wall queue full", shortID(comm.ID))
		return
	}
	if secret != "" {
		c.pushWallHeld(comm.ID, secret)
	}
}

// botReviewReported asks the assistant to review one reported wall line.
func (c *Client) botReviewReported(communityID, secret string, ts int64) {
	c.mu.RLock()
	comm, joined := c.communityByID(communityID)
	server := c.config.ServerURL
	generation := c.configGeneration
	var text string
	if joined {
		for _, m := range c.wall[comm.ID] {
			if m.TS == ts {
				text = m.Text
				break
			}
		}
	}
	c.mu.RUnlock()
	if !joined || text == "" || secret != comm.Secret {
		return
	}
	action, _, err := c.askWallReview(server, comm.ID, wallProse(text), "report")
	if err != nil {
		log.Printf("LLM review failed: %v", err)
		return
	}
	log.Printf("LLM review of reported msg: action=%s", action)
	if action == "censor" || action == "ban" {
		if err := c.deleteWallMessageForConfig(comm, server, generation, ts); err != nil {
			log.Printf("LLM wall delete failed: %v", err)
			return
		}
		log.Printf("bot auto-deleted reported message in %s", shortID(comm.ID))
	}
}

// deleteWallMessage hides one post and publishes a delete record.
// The author can do this for a post that is on screen. The moderator can
// also do it for a reported post that is outside that window. The matching
// report lines leave the local list at once. A later download puts them
// back if the server did not store the delete. If the queue is full, the
// operation is refused without hiding the message locally.
func (c *Client) deleteWallMessage(communityID string, ts int64) error {
	if err := c.lockWallEdit(communityID); err != nil {
		return err
	}
	defer c.wallFlush.Unlock()
	return c.deleteWallMessageHeld(communityID, ts)
}

// deleteWallMessageForConfig deletes a line only if the configuration that
// requested the asynchronous review is still current. The wall edit lock makes
// the check and deletion atomic with community leave.
func (c *Client) deleteWallMessageForConfig(comm CommunityConfig, server string, generation uint64, ts int64) error {
	if err := c.lockWallEdit(comm.ID); err != nil {
		return err
	}
	defer c.wallFlush.Unlock()
	c.mu.RLock()
	current := c.communityRequestCurrentLocked(comm, server, generation)
	c.mu.RUnlock()
	if !current {
		return fmt.Errorf("community configuration changed")
	}
	return c.deleteWallMessageHeld(comm.ID, ts)
}

// deleteWallMessageHeld is deleteWallMessage with wallFlush already held.
func (c *Client) deleteWallMessageHeld(communityID string, ts int64) error {
	c.mu.Lock()
	moderator := c.creatorOf != nil && c.creatorOf[communityID]
	msgs := c.wall[communityID]
	var kept []ChatMsg
	var drops []string
	removed := false
	for _, m := range msgs {
		if m.TS != ts {
			kept = append(kept, m)
			continue
		}
		// Check authorization again under the lock. The UI pre-check is only a
		// convenience and may be stale after a role transfer. A member can remove
		// only their own messages, even when several authors share a timestamp.
		if m.From != c.identity.ID && !moderator {
			kept = append(kept, m)
			continue
		}
		removed = true
		// The ciphertext leaves the server only for the author or the moderator.
		// A delete record still hides it on honest clients when there is no hash.
		if m.Rec != "" {
			drops = append(drops, m.Rec)
		}
	}
	if !removed && !moderator {
		c.mu.Unlock()
		return fmt.Errorf("not allowed to delete this wall message")
	}
	if removed || (moderator && ts != 0) {
		plain, _ := json.Marshal(struct {
			TS int64 `json:"ts"`
		}{ts})
		rev := c.wallRev[communityID] + 1
		if !c.enqueueWallJob(communityID, wallJob{Kind: "delete", Plain: plain, Rev: rev}) {
			c.mu.Unlock()
			return fmt.Errorf("file d'attente du mur pleine")
		}
		for _, hash := range drops {
			c.enqueueWallJob(communityID, wallJob{Kind: "drop", Hash: hash, Rev: rev})
		}
		c.omitWallReports(communityID, ts)
		c.bumpWallRev(communityID)
	}
	if removed {
		c.wall[communityID] = kept
	}
	c.mu.Unlock()
	c.saveWall(communityID)

	var secret string
	c.mu.RLock()
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			secret = comm.Secret
			break
		}
	}
	c.mu.RUnlock()
	if secret != "" {
		c.pushWallHeld(communityID, secret)
	}
	return nil
}

// ignoreWallReport publishes a moderator ignore for one message time.
// The post stays. The local report lines leave until the next download.
// A member is refused, and a full queue leaves the lines in place.
func (c *Client) ignoreWallReport(communityID string, ts int64) error {
	if err := c.lockWallEdit(communityID); err != nil {
		return err
	}
	defer c.wallFlush.Unlock()
	c.mu.Lock()
	if c.creatorOf == nil || !c.creatorOf[communityID] || ts == 0 {
		c.mu.Unlock()
		return fmt.Errorf("not moderator")
	}
	plain, _ := json.Marshal(struct {
		TS int64 `json:"ts"`
	}{ts})
	c.bumpWallRev(communityID)
	rev := c.wallRev[communityID]
	queued := c.enqueueWallJob(communityID, wallJob{Kind: "ignore", Plain: plain, Rev: rev})
	if queued {
		c.omitWallReports(communityID, ts)
	}
	c.mu.Unlock()
	if !queued {
		return fmt.Errorf("file d'attente du mur pleine")
	}
	var secret string
	c.mu.RLock()
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			secret = comm.Secret
			break
		}
	}
	c.mu.RUnlock()
	if secret != "" {
		c.pushWallHeld(communityID, secret)
	}
	return nil
}

// wallConfirmDelay is how long the dot stays amber after an upload before the client reads the server copy back.
// The page polls every 2 seconds, so the amber state has to outlast that first refresh.
const wallConfirmDelay = 2 * time.Second

// saveWall writes one joined community wall next to the client config so a
// restart can show it before the server answers. The read lock remains held
// through the write: forgetCommunity takes the write lock and removes the file,
// so a late save cannot recreate a departed community's wall.
func (c *Client) saveWall(communityID string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if _, joined := c.communityByID(communityID); !joined {
		return
	}
	msgs := append([]ChatMsg(nil), c.wall[communityID]...)
	if err := os.MkdirAll(statePath("walls"), 0700); err != nil {
		log.Printf("wall dir: %v", err)
		return
	}
	b, err := json.Marshal(msgs)
	if err != nil {
		return
	}
	if err := os.WriteFile(c.wallPath(communityID), b, 0600); err != nil {
		log.Printf("wall save %s: %v", communityID[:min(8, len(communityID))], err)
	}
}

// loadWalls restores local wall copies for joined communities at startup.
// A file left behind by an removed configuration is not imported: the wall
// endpoint must never expose messages from a community this client no longer
// belongs to. The membership check is repeated after reading the file so a
// concurrent configuration change cannot publish a stale copy.
func (c *Client) loadWalls() {
	dir := statePath("walls")
	os.MkdirAll(dir, 0700)
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	c.mu.RUnlock()
	for _, comm := range comms {
		cid := comm.ID
		if cid == "" {
			continue
		}
		b, err := os.ReadFile(c.wallPath(cid))
		if err != nil {
			continue
		}
		var msgs []ChatMsg
		if json.Unmarshal(b, &msgs) != nil {
			continue
		}
		cleanWallMessages(msgs)
		self := ""
		if c.identity != nil {
			self = c.identity.ID
		}
		msgs = dropForeignPending(msgs, self)
		c.mu.Lock()
		if _, joined := c.communityByID(cid); !joined {
			c.mu.Unlock()
			continue
		}
		c.wall[cid] = msgs
		c.mu.Unlock()
	}
}

// wallSyncInterval keeps the encrypted wall download slower than the heartbeat,
// so a short heartbeat does not reload the wall on every tick.
const wallSyncInterval = 64 * time.Second

// wallPageSize is how many wall messages one load adds.
// The button that asks for older messages stays hidden until a full page is not enough.
const wallPageSize = 4

// syncAllWalls downloads the encrypted wall of every joined community.
func (c *Client) syncAllWalls() {
	if !c.serverWorkAllowed() {
		return
	}
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	generation := c.configGeneration
	c.mu.RUnlock()
	for _, comm := range comms {
		c.syncWallForConfig(comm, server, generation, 0)
	}
}

// handleWallUI posts a reviewed wall line or returns the local wall.
func (c *Client) handleWallUI(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var req struct {
			Community string `json:"community"`
			Text      string `json:"text"`
		}
		if err := decodeJSON(r, 1<<20, &req); err != nil || strings.TrimSpace(req.Text) == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var cid string
		c.mu.RLock()
		if comm, ok := c.communityByIDOrName(req.Community); ok {
			cid = comm.ID
		}
		c.mu.RUnlock()
		if cid == "" {
			http.Error(w, "unknown community", http.StatusBadRequest)
			return
		}
		warn, err := c.postReviewedWall(cid, req.Text)
		if err != nil {
			if errors.Is(err, errWallBlocked) {
				writePlain(w, http.StatusBadRequest, errWallBlocked.Error())
				return
			} else if errors.Is(err, errWallBanned) {
				writePlain(w, http.StatusBadRequest, errWallBanned.Error())
				return
			}
			if errors.Is(err, errWallReviewDown) {
				writePlain(w, http.StatusServiceUnavailable, errWallReviewDown.Error())
				return
			}
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if warn {
			writePlain(w, http.StatusOK, "warn")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// GET
	c.mu.RLock()
	defer c.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(c.wall)
}

// handleWallReportUI records a local wall report.
func (c *Client) handleWallReportUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Community string `json:"community"`
		TS        int64  `json:"ts"`
	}
	if err := decodeJSON(r, 4096, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := c.reportWallMessage(req.Community, req.TS); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
