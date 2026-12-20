package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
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

// postWall stores a wall message, sends it to connected peers, and pushes the encrypted wall.
func (c *Client) postWall(communityID, text string) error {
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
		if err := sec.WriteMessage(wire); err != nil {
			log.Printf("send wall to %s: %v", peer[:8], err)
		}
	}
	for _, peer := range relayPeers {
		if err := client.RelayMessage(server, communityID, relaySecret, peer, string(wire), c.identity); err != nil {
			log.Printf("relay wall to %s: %v", peer[:8], err)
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
	var secret string
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			secret = comm.Secret
			break
		}
	}
	if secret != "" {
		go c.pushWall(communityID, secret)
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
		if _, linked := c.conns[peer]; linked && c.linkCommunity[peer] == communityID {
			direct = append(direct, peer)
			continue
		}
		if c.relayMode[peer] {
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
	c.setWallLoading(communityID, true)
	defer c.setWallLoading(communityID, false)
	if secret != "" {
		c.pushWall(communityID, secret)
	}
	url := fmt.Sprintf("%s/v1/wall?community_id=%s&offset=%d&limit=%d", c.config.ServerURL, communityID, offset, wallPageSize)
	resp, err := httpClient.Get(url)
	if err != nil {
		c.noteWallMiss(communityID, offset)
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		c.noteWallMiss(communityID, offset)
		return false
	}
	// The chain cap is 48 MiB of ciphertext. Stop past that so a huge body is not buffered.
	body, err := io.ReadAll(io.LimitReader(resp.Body, 52<<20))
	if err != nil {
		c.noteWallMiss(communityID, offset)
		return false
	}
	var out wallDownload
	if json.Unmarshal(body, &out) != nil {
		c.noteWallMiss(communityID, offset)
		return false
	}
	c.absorbWall(communityID, secret, offset, out)
	return true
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
// The author of the message cannot report it.
func (c *Client) reportWallMessage(communityID string, ts int64) error {
	c.mu.Lock()
	for i, m := range c.wall[communityID] {
		if m.TS != ts {
			continue
		}
		if m.From == c.identity.ID {
			c.mu.Unlock()
			return fmt.Errorf("tu ne peux pas signaler ton propre message")
		}
		c.wall[communityID][i].Reported = true
		c.wall[communityID][i].Reports++
		c.bumpWallRev(communityID)
		plain, _ := json.Marshal(struct {
			TS int64 `json:"ts"`
		}{ts})
		c.enqueueWallJob(communityID, wallJob{Kind: "report", Plain: plain, Rev: c.wallRev[communityID]})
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
		c.pushWall(communityID, secret)
	}
	// The server administrator decides whether a report is re-read.
	// The client only forwards the text, because the wall stored on the server is encrypted.
	if review && secret != "" {
		go c.botReviewReported(communityID, secret, ts)
	}
	return nil
}

// botReviewReported asks the assistant to review one reported wall line.
func (c *Client) botReviewReported(communityID, secret string, ts int64) {
	c.mu.RLock()
	var text string
	for _, m := range c.wall[communityID] {
		if m.TS == ts {
			text = m.Text
			break
		}
	}
	c.mu.RUnlock()
	if text == "" {
		return
	}
	c.mu.RLock()
	server := c.config.ServerURL
	c.mu.RUnlock()
	action, err := c.askWallReview(server, communityID, wallProse(text), "report")
	if err != nil {
		log.Printf("LLM review failed: %v", err)
		return
	}
	log.Printf("LLM review of reported msg: action=%s", action)
	if action == "censor" || action == "ban" {
		c.deleteWallMessage(communityID, ts)
		log.Printf("bot auto-deleted reported message in %s", communityID[:8])
	}
}

// deleteWallMessage hides one post and publishes a delete record.
// The author can do this for a post that is on screen. The moderator can
// also do it for a reported post that is outside that window. The matching
// report lines leave the local list at once. A later download puts them
// back if the server did not store the delete.
func (c *Client) deleteWallMessage(communityID string, ts int64) error {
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
		removed = true
		// The ciphertext leaves the server only for the author or the moderator.
		// A delete record still hides it on honest clients when there is no hash.
		if m.Rec != "" && (m.From == c.identity.ID || moderator) {
			drops = append(drops, m.Rec)
		}
	}
	if removed || (moderator && ts != 0) {
		c.bumpWallRev(communityID)
		plain, _ := json.Marshal(struct {
			TS int64 `json:"ts"`
		}{ts})
		rev := c.wallRev[communityID]
		if c.enqueueWallJob(communityID, wallJob{Kind: "delete", Plain: plain, Rev: rev}) {
			for _, hash := range drops {
				c.enqueueWallJob(communityID, wallJob{Kind: "drop", Hash: hash, Rev: rev})
			}
			c.omitWallReports(communityID, ts)
		}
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
		c.pushWall(communityID, secret)
	}
	return nil
}

// ignoreWallReport publishes a moderator ignore for one message time.
// The post stays. The local report lines leave until the next download.
// A member is refused, and a full queue leaves the lines in place.
func (c *Client) ignoreWallReport(communityID string, ts int64) error {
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
		c.pushWall(communityID, secret)
	}
	return nil
}

// wallConfirmDelay is how long the dot stays amber after an upload before the client reads the server copy back.
// The page polls every 2 seconds, so the amber state has to outlast that first refresh.
const wallConfirmDelay = 2 * time.Second

// saveWall writes one community wall next to the client config so a restart can show it
// before the server answers, and can upload it again if the server copy is missing.
func (c *Client) saveWall(communityID string) {
	c.mu.RLock()
	msgs := append([]ChatMsg(nil), c.wall[communityID]...)
	c.mu.RUnlock()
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

// loadWalls restores the local wall copies at startup.
func (c *Client) loadWalls() {
	dir := statePath("walls")
	os.MkdirAll(dir, 0700)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		cid := strings.TrimSuffix(e.Name(), ".json")
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var msgs []ChatMsg
		if json.Unmarshal(b, &msgs) == nil {
			cleanWallMessages(msgs)
			self := ""
			if c.identity != nil {
				self = c.identity.ID
			}
			msgs = dropForeignPending(msgs, self)
			c.mu.Lock()
			c.wall[cid] = msgs
			c.mu.Unlock()
		}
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
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	c.mu.RUnlock()
	for _, comm := range comms {
		c.syncWall(comm.ID, comm.Secret, 0)
	}
}

// handleWallUI posts a reviewed wall line or returns the local wall.
func (c *Client) handleWallUI(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var req struct {
			Community string `json:"community"`
			Text      string `json:"text"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || strings.TrimSpace(req.Text) == "" {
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
	_ = decodeJSON(r, 4096, &req)
	if err := c.reportWallMessage(req.Community, req.TS); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
