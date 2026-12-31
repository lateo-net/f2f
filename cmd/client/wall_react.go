package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"f2f/internal/protocol"
)

// wallEmojiNames are the only reactions a wall post accepts.
// The same names are the keys of emojiByName in the home page.
var wallEmojiNames = []string{
	"lol", "smile", "happy", "grin", "blush", "wink", "heart_eyes", "cool",
	"think", "sad", "angry", "thumbsup", "thumbsdown", "clap", "pray",
	"party", "heart", "fire", "ok", "no",
}

// maxWallReactionPeers caps how many members can be counted on one emoji.
// A longer list would let one post grow the encrypted wall without limit.
const maxWallReactionPeers = 200

// wallReactGap is the shortest pause between two reactions from this client.
// Tests set it to zero. A burst of clicks would otherwise re-upload the wall each time.
var wallReactGap = time.Second

// wallEmojiOK reports whether name is one of the emojis the wall can count.
func wallEmojiOK(name string) bool {
	for _, n := range wallEmojiNames {
		if n == name {
			return true
		}
	}
	return false
}

// cleanWallMessages drops reaction keys and peer ids the wall does not accept.
// Historical nicknames are sanitized and truncated at reception; NameHostile
// keeps the warning when the same messages are cleaned again.
func cleanWallMessages(msgs []ChatMsg) {
	for i := range msgs {
		msgs[i].Reactions = cleanReactions(msgs[i].Reactions)
		name, conforming := protocol.SanitizeNickname(msgs[i].Name)
		msgs[i].Name = name
		msgs[i].NameHostile = msgs[i].NameHostile || !conforming
	}
}

// cleanReactions keeps known emoji names and distinct valid peer ids.
// A member counted on several emojis stays on the first of those names only.
// An empty result is nil so the field stays out of the stored wall.
func cleanReactions(cur map[string][]string) map[string][]string {
	if len(cur) == 0 {
		return nil
	}
	next := map[string][]string{}
	taken := map[string]bool{}
	for _, name := range wallEmojiNames {
		var peers []string
		for _, id := range distinctPeers(cur[name]) {
			if taken[id] {
				continue
			}
			taken[id] = true
			peers = append(peers, id)
		}
		if len(peers) > 0 {
			next[name] = peers
		}
	}
	if len(next) == 0 {
		return nil
	}
	return next
}

// distinctPeers returns up to maxWallReactionPeers unique valid peer ids, in order.
func distinctPeers(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !validHexID(id) || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
		if len(out) >= maxWallReactionPeers {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// toggleReaction sets peer's single reaction on a post.
// A second click on the same emoji removes it. Another emoji replaces the previous one.
// The returned map is a copy. A full emoji list refuses a new member and leaves the old reaction.
func toggleReaction(cur map[string][]string, name, peer string) (map[string][]string, error) {
	if !wallEmojiOK(name) || !validHexID(peer) {
		return cleanReactions(cur), errReactionRefused
	}
	next := cleanReactions(cur)
	if next == nil {
		next = map[string][]string{}
	}
	var kept []string
	already := false
	for _, id := range next[name] {
		if id == peer {
			already = true
			continue
		}
		kept = append(kept, id)
	}
	if already {
		if len(kept) == 0 {
			delete(next, name)
		} else {
			next[name] = kept
		}
		if len(next) == 0 {
			return nil, nil
		}
		return next, nil
	}
	if len(next[name]) >= maxWallReactionPeers {
		return next, errReactionFull
	}
	for emoji, ids := range next {
		if emoji == name {
			continue
		}
		var filtered []string
		for _, id := range ids {
			if id != peer {
				filtered = append(filtered, id)
			}
		}
		if len(filtered) == 0 {
			delete(next, emoji)
		} else if len(filtered) != len(ids) {
			next[emoji] = filtered
		}
	}
	next[name] = append(append([]string{}, next[name]...), peer)
	return next, nil
}

// errReactionRefused is an unknown emoji or an unusable peer id.
var errReactionRefused = errString("réaction refusée")

// errReactionFull means this emoji already counts as many members as allowed.
var errReactionFull = errString("trop de réactions sur ce message")

// errString is a small error type so reaction errors can be compared in tests.
type errString string

func (e errString) Error() string { return string(e) }

// reactWallMessage toggles this client's reaction on one wall post and uploads the wall.
func (c *Client) reactWallMessage(communityID, name string, ts int64) error {
	if !wallEmojiOK(name) {
		return errReactionRefused
	}
	if err := c.lockWallEdit(communityID); err != nil {
		return err
	}
	defer c.wallFlush.Unlock()
	c.mu.Lock()
	if wallReactGap > 0 && time.Since(c.lastWallReact) < wallReactGap {
		c.mu.Unlock()
		return errString("patiente un instant")
	}
	var secret string
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			secret = comm.Secret
			break
		}
	}
	found := false
	for i, m := range c.wall[communityID] {
		if m.TS != ts {
			continue
		}
		next, err := toggleReaction(m.Reactions, name, c.identity.ID)
		if err != nil {
			c.mu.Unlock()
			return err
		}
		on := false
		for _, id := range next[name] {
			if id == c.identity.ID {
				on = true
				break
			}
		}
		// The server log is replayed, so the record says on or off, not "toggle".
		plain, _ := json.Marshal(struct {
			TS   int64  `json:"ts"`
			Name string `json:"name"`
			On   bool   `json:"on"`
		}{ts, name, on})
		// Do not change the visible reaction when the operation cannot be queued.
		// Otherwise a full queue would make the local view diverge until a restart.
		rev := c.wallRev[communityID] + 1
		if !c.enqueueWallJob(communityID, wallJob{Kind: "react", Plain: plain, Rev: rev}) {
			c.mu.Unlock()
			return fmt.Errorf("file d'attente du mur pleine")
		}
		c.wall[communityID][i].Reactions = next
		c.lastWallReact = time.Now()
		c.bumpWallRev(communityID)
		found = true
		break
	}
	c.mu.Unlock()
	if !found {
		return errString("message introuvable")
	}
	c.saveWall(communityID)
	if secret != "" {
		go c.pushWall(communityID, secret)
	}
	return nil
}

// handleWallReact toggles one emoji reaction on a wall post.
func (c *Client) handleWallReact(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Community string `json:"community"`
		TS        int64  `json:"ts"`
		Name      string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || req.Community == "" || req.Name == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	c.mu.RLock()
	cid := ""
	if comm, ok := c.communityByIDOrName(req.Community); ok {
		cid = comm.ID
	}
	c.mu.RUnlock()
	if cid == "" {
		http.Error(w, "unknown community", http.StatusBadRequest)
		return
	}
	if err := c.reactWallMessage(cid, req.Name, req.TS); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
