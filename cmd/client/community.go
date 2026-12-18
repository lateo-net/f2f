package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"f2f/internal/client"
	"f2f/internal/i18n"
	"f2f/internal/invite"
	"f2f/internal/protocol"
)

// solvePoW searches for a nonce that satisfies protocol.VerifyPoW.
// Difficulty protocol.PowDifficulty is millions of hashes: expect several
// seconds, sometimes longer. The loop yields briefly so the process stays responsive.
func solvePoW(challenge string, difficulty int) string {
	var nonce uint64
	for {
		nonce++
		candidate := fmt.Sprintf("%d", nonce)
		if protocol.VerifyPoW(challenge, candidate, difficulty) {
			return candidate
		}
		if nonce%100000 == 0 {
			time.Sleep(time.Millisecond)
		}
	}
}

// fetchCreateChallenge asks the server for a single-use creation puzzle.
func (c *Client) fetchCreateChallenge() (string, error) {
	req, err := http.NewRequest(http.MethodGet, c.config.ServerURL+"/v1/community/challenge", nil)
	if err != nil {
		return "", err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("server unreachable: %v", err)
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("server rejected: %s", strings.TrimSpace(string(msg)))
	}
	var out struct {
		Challenge  string `json:"challenge"`
		Difficulty int    `json:"difficulty"`
	}
	if err := json.Unmarshal(msg, &out); err != nil || out.Challenge == "" {
		return "", fmt.Errorf("réponse de défi invalide")
	}
	if out.Difficulty != protocol.PowDifficulty {
		return "", fmt.Errorf("serveur incompatible (preuve de travail %d, ce client attend %d)", out.Difficulty, protocol.PowDifficulty)
	}
	return out.Challenge, nil
}

// addCommunity validates the secret, solves the server's proof-of-work, and registers the community.
func (c *Client) addCommunity(name, secret string) error {
	if err := validateSecret(secret); err != nil {
		return err
	}
	challenge, err := c.fetchCreateChallenge()
	if err != nil {
		return err
	}
	log.Printf("solving PoW for community %s (difficulty %d, this takes several seconds)...", name, protocol.PowDifficulty)
	nonce := solvePoW(challenge, protocol.PowDifficulty)
	log.Printf("PoW solved")
	cid := protocol.CommunityID(name, secret)
	ts := time.Now().Unix()
	sig := c.identity.Sign(cid, c.identity.ID, ts, []byte(name))
	body := map[string]any{
		"name":       name,
		"secret":     secret,
		"peer_id":    c.identity.ID,
		"timestamp":  ts,
		"signature":  base64.StdEncoding.EncodeToString(sig),
		"public_key": base64.StdEncoding.EncodeToString(c.identity.PublicKey),
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequest("POST", c.config.ServerURL+"/v1/community/create", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-PoW-Challenge", challenge)
	req.Header.Set("X-PoW-Nonce", nonce)
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("server unreachable: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("server rejected: %s", strings.TrimSpace(string(msg)))
	}
	c.mu.Lock()
	c.config.Communities = append(c.config.Communities, CommunityConfig{
		Name:   name,
		Secret: secret,
		ID:     cid,
	})
	c.mu.Unlock()
	c.saveConfig()
	return nil
}

// leaveCommunity tells the server this peer is dropping the community, then forgets it locally.
// The creator posts a wall notice first, so the role can be taken with /claim and the community is not left silent.
func (c *Client) leaveCommunity(communityID string) error {
	c.mu.RLock()
	lang := c.config.Language
	server := c.config.ServerURL
	var name, secret string
	var found bool
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			name, secret = comm.Name, comm.Secret
			found = true
			break
		}
	}
	c.mu.RUnlock()
	if !found {
		return fmt.Errorf("communauté inconnue")
	}
	role, err := client.GetRole(server, communityID, c.identity)
	if err != nil {
		return fmt.Errorf("serveur injoignable")
	}
	if role == "creator" {
		c.mu.Lock()
		if c.creatorOf == nil {
			c.creatorOf = map[string]bool{}
		}
		c.creatorOf[communityID] = true
		c.mu.Unlock()
		text := i18n.Dict(lang)["creator_left_wall"]
		if err := c.postWall(communityID, text); err != nil {
			return err
		}
		// postWall uploads in the background. Push once more here so the notice
		// is on the server before this client drops the secret.
		c.pushWall(communityID, secret)
	}
	if err := client.Leave(server, communityID, c.identity); err != nil {
		return err
	}
	c.forgetCommunity(communityID, name)
	return nil
}

// forgetCommunity removes a community from this client: config, restricted shares, and local wall.
// A peer connection stays up when that peer is still a member of another joined community.
func (c *Client) forgetCommunity(id, name string) {
	c.mu.Lock()
	kept := make([]CommunityConfig, 0, len(c.config.Communities))
	for _, comm := range c.config.Communities {
		if comm.ID != id {
			kept = append(kept, comm)
		}
	}
	c.config.Communities = kept
	dirs := make([]SharedDir, 0, len(c.config.SharedDirs))
	for _, sd := range c.config.SharedDirs {
		if sd.Community == id || (name != "" && sd.Community == name) {
			continue
		}
		dirs = append(dirs, sd)
	}
	c.config.SharedDirs = dirs
	delete(c.peers, id)
	delete(c.chat, id)
	delete(c.wall, id)
	keptDeliveries := c.chatOutbox[:0]
	for _, delivery := range c.chatOutbox {
		if delivery.CommunityID != id {
			keptDeliveries = append(keptDeliveries, delivery)
		}
	}
	c.chatOutbox = keptDeliveries
	for key := range c.seenDeliveries {
		if strings.HasPrefix(key, id+"|") {
			delete(c.seenDeliveries, key)
		}
	}
	if c.wallLoading != nil {
		delete(c.wallLoading, id)
	}
	delete(c.wallReports, id)
	if c.creatorOf != nil {
		delete(c.creatorOf, id)
	}
	c.moderator = false
	for _, yes := range c.creatorOf {
		if yes {
			c.moderator = true
			break
		}
	}
	c.mu.Unlock()
	if err := c.persistChatOutbox(); err != nil {
		log.Printf("save pending chat messages: %v", err)
	}
	_ = os.Remove(c.wallPath(id))
	if err := c.saveConfig(); err != nil {
		log.Printf("save config: %v", err)
	}
	if !c.indexStop() {
		c.reindex()
		c.pushIndexes()
	}
	log.Printf("left community %s", id[:min(8, len(id))])
}

// transferCommunity gives the creator role to a peer who is online, then posts it on the wall.
func (c *Client) transferCommunity(communityID, target string) error {
	if !validHexID(target) || target == c.identity.ID {
		return fmt.Errorf("pair invalide")
	}
	c.mu.RLock()
	lang := c.config.Language
	server := c.config.ServerURL
	var secret string
	var found bool
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			secret = comm.Secret
			found = true
			break
		}
	}
	c.mu.RUnlock()
	if !found {
		return fmt.Errorf("communauté inconnue")
	}
	if err := client.Transfer(server, communityID, target, c.identity); err != nil {
		return err
	}
	short := target
	if len(short) > 8 {
		short = short[:8]
	}
	text := strings.ReplaceAll(i18n.Dict(lang)["creator_transferred_wall"], "{peer}", short)
	if err := c.postWall(communityID, text); err != nil {
		log.Printf("wall after transfer: %v", err)
	} else if secret != "" {
		c.pushWall(communityID, secret)
	}
	c.mu.Lock()
	if c.creatorOf == nil {
		c.creatorOf = map[string]bool{}
	}
	delete(c.creatorOf, communityID)
	c.moderator = false
	for _, yes := range c.creatorOf {
		if yes {
			c.moderator = true
			break
		}
	}
	c.mu.Unlock()
	return nil
}

// validHexID accepts the peer identifiers this client shows in the participant list.
func validHexID(id string) bool {
	return protocol.ValidPeerID(id)
}

// offerBackup (experimental) declares how much space this peer offers for community backups.
func (c *Client) offerBackup(community string, quotaGB int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, o := range c.config.BackupOffers {
		if o.Community == community {
			c.config.BackupOffers[i].QuotaGB = quotaGB
			if err := c.writeConfig(); err != nil {
				log.Printf("save config: %v", err)
			}
			return
		}
	}
	c.config.BackupOffers = append(c.config.BackupOffers, BackupOffer{
		Community: community,
		QuotaGB:   quotaGB,
	})
	if err := c.writeConfig(); err != nil {
		log.Printf("save config: %v", err)
	}
	log.Printf("[experimental] backup offer: %d GB for %s", quotaGB, community)
}

// requestBackup (experimental) marks a directory to be backed up on the community.
// Ordinary shared directories are not eligible.
func (c *Client) requestBackup(path, community string) error {
	// refuse if path is already a shared dir
	for _, sd := range c.config.SharedDirs {
		if sd.Path == path {
			return fmt.Errorf("shared directories cannot be backed up")
		}
	}
	c.mu.Lock()
	c.config.BackupJobs = append(c.config.BackupJobs, BackupJob{
		Path:      path,
		Community: community,
		Status:    "pending",
	})
	c.mu.Unlock()
	c.saveConfig()
	log.Printf("[experimental] backup requested: %s → %s", path, community)
	return nil
}

// addSharedDir shares a directory, optionally limited to one community, and refreshes the index.
// A system tree, the volume root, another account, and the configuration directory
// are refused. The account itself is stored only when confirm is true.
// The stored path is the resolved one, so a later index does not follow a symlink
// back into a refused tree. Folders already present in the config are left as they are.
func (c *Client) addSharedDir(path, community string, confirm bool) error {
	clean, err := classifyShare(path)
	if err != nil && (!errors.Is(err, errShareConfirm) || !confirm) {
		return err
	}
	c.mu.Lock()
	c.config.SharedDirs = append(c.config.SharedDirs, SharedDir{
		Path:      clean,
		Community: community, // empty = all
	})
	if community == "" && sameDir(clean, c.config.DownloadDir) {
		c.config.ShareDownloads = true
	}
	c.mu.Unlock()
	c.saveConfig()
	if c.indexStop() {
		log.Println("index paused, the new folder will be indexed on resume")
		return nil
	}
	c.reindex()
	c.pushIndexes() // push only when a directory is explicitly added
	return nil
}

// removeSharedDir stops sharing a directory and rebuilds the index without it.
// community must match the restriction stored with the directory (empty means all communities).
func (c *Client) removeSharedDir(path, community string) {
	c.mu.Lock()
	kept := make([]SharedDir, 0, len(c.config.SharedDirs))
	for _, sd := range c.config.SharedDirs {
		if sd.Path == path && sd.Community == community {
			continue
		}
		kept = append(kept, sd)
	}
	c.config.SharedDirs = kept
	if community == "" && sameDir(path, c.config.DownloadDir) {
		c.config.ShareDownloads = false
	}
	c.mu.Unlock()
	c.saveConfig()
	if c.indexStop() {
		log.Println("index paused, the share list will be indexed on resume")
		return
	}
	c.reindex()
	c.pushIndexes()
}

// inviteFilename keeps a community name safe inside a download header.
func inviteFilename(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "invitation"
	}
	return b.String()
}

// handleBackupOffer records a distributed backup offer.
func (c *Client) handleBackupOffer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Community string `json:"community"`
		QuotaGB   int    `json:"quota_gb"`
	}
	_ = decodeJSON(r, 4096, &req)
	c.offerBackup(req.Community, req.QuotaGB)
	w.WriteHeader(http.StatusNoContent)
}

// handleBackupRequest asks a peer for a stored backup.
func (c *Client) handleBackupRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Path      string `json:"path"`
		Community string `json:"community"`
	}
	_ = decodeJSON(r, 4096, &req)
	if err := c.requestBackup(req.Path, req.Community); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Write([]byte("sauvegarde demandée (expérimental)"))
}

// handleLeaveUI leaves one community.
func (c *Client) handleLeaveUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var leaveReq struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&leaveReq); err != nil || leaveReq.ID == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := c.leaveCommunity(leaveReq.ID); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleTransferUI hands the moderator role to another peer.
func (c *Client) handleTransferUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var transferReq struct {
		Community string `json:"community"`
		Target    string `json:"target"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&transferReq); err != nil || transferReq.Community == "" || transferReq.Target == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := c.transferCommunity(transferReq.Community, transferReq.Target); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleAddCommunityUI joins or creates a community.
func (c *Client) handleAddCommunityUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Name   string `json:"name"`
		Secret string `json:"secret"`
	}
	if err := decodeJSON(r, 4096, &req); err != nil || req.Name == "" || req.Secret == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := c.addCommunity(req.Name, req.Secret); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleAddDirUI shares one directory after the local checks.
func (c *Client) handleAddDirUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Dir       string `json:"dir"`
		Community string `json:"community"` // optional
		Confirm   bool   `json:"confirm"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req); err != nil || req.Dir == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := c.addSharedDir(req.Dir, req.Community, req.Confirm); err != nil {
		// Short tokens: the page translates them. A newline would break the comparison.
		if errors.Is(err, errShareConfirm) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, "confirm")
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, "refused")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleModUI forwards a signed moderation action.
func (c *Client) handleModUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Community string `json:"community"`
		Target    string `json:"target"`
		Action    string `json:"action"`
	}
	if err := decodeJSON(r, 4096, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	err := client.Moderate(c.config.ServerURL, req.Community, req.Action, req.Target, c.identity)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleInviteFile downloads one invitation.
func (c *Client) handleInviteFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	id := r.URL.Query().Get("id")
	if id == "" {
		http.Error(w, "missing", http.StatusBadRequest)
		return
	}
	c.mu.RLock()
	var name, secret, server string
	for _, comm := range c.config.Communities {
		if comm.ID == id {
			name, secret = comm.Name, comm.Secret
			break
		}
	}
	server = c.config.ServerURL
	c.mu.RUnlock()
	if name == "" || secret == "" {
		http.Error(w, "communauté inconnue", http.StatusNotFound)
		return
	}
	inv := invite.New(name, secret, server)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="`+inviteFilename(name)+`.f2finvite"`)
	json.NewEncoder(w).Encode(inv)
}

// handleImportInvite joins the community named by an invitation.
func (c *Client) handleImportInvite(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var inv invite.File
	if err := decodeJSON(r, 8192, &inv); err != nil {
		http.Error(w, "bad invite", http.StatusBadRequest)
		return
	}
	if err := inv.Validate(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := c.addCommunity(inv.Name, inv.Secret); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if inv.Server != "" {
		c.mu.Lock()
		c.config.ServerURL = inv.Server
		c.mu.Unlock()
		c.saveConfig()
	}
	w.WriteHeader(http.StatusNoContent)
}
