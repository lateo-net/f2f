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

// fetchCreateChallenge asks the server snapshot for a single-use creation puzzle.
func (c *Client) fetchCreateChallenge(server string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, server+"/v1/community/challenge", nil)
	if err != nil {
		return "", err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("server unreachable: %v", err)
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusForbidden {
		return "", errCreateCommunityForbidden
	}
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

var (
	errCreateCommunityExists    = errors.New("community already exists")
	errCreateCommunityForbidden = errors.New("community creation forbidden")
)

// communityConfigConflict reports whether adding or renaming a community would
// make display names or identifiers ambiguous. The caller holds c.mu.
func communityConfigConflict(comms []CommunityConfig, name, cid string) bool {
	if name == cid {
		return true
	}
	for _, other := range comms {
		if other.ID == cid {
			continue
		}
		if other.Name == name || other.ID == name || other.Name == cid {
			return true
		}
	}
	return false
}

// communityNameAvailable checks a proposed name and derived identifier before
// a network creation or join. The caller does not hold c.mu.
func (c *Client) communityNameAvailable(name, cid string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return !communityConfigConflict(c.config.Communities, name, cid)
}

// storeCommunity saves a local community without creating duplicate or
// ambiguous entries. It returns an error instead of silently ignoring a
// conflicting configuration update.
func (c *Client) storeCommunity(name, secret, cid string) error {
	return c.storeCommunityConfig(name, secret, cid, "")
}

// storeCommunityConfig saves a community and, when server is non-empty,
// replaces the configured server in the same critical section. A server change
// invalidates old asynchronous responses and resets server-scoped theme state.
func (c *Client) storeCommunityConfig(name, secret, cid, server string) error {
	c.mu.Lock()
	err := c.storeCommunityConfigLocked(name, secret, cid, server)
	c.mu.Unlock()
	if err != nil {
		return err
	}
	return c.saveConfig()
}

// storeCommunityConfigLocked applies a community/server update while c.mu is
// held. The caller persists the configuration after releasing the lock.
func (c *Client) storeCommunityConfigLocked(name, secret, cid, server string) error {
	if communityConfigConflict(c.config.Communities, name, cid) {
		return fmt.Errorf("nom de communauté ambigu ou déjà utilisé")
	}
	if server != "" && c.config.ServerURL != server {
		c.config.ServerURL = server
		c.configGeneration++
		c.resetThemeForServerLocked()
		c.invalidateServerStateLocked()
	}
	found := false
	for i := range c.config.Communities {
		if c.config.Communities[i].ID == cid {
			c.config.Communities[i].Name = name
			c.config.Communities[i].Secret = secret
			found = true
			break
		}
	}
	if !found {
		c.config.Communities = append(c.config.Communities, CommunityConfig{Name: name, Secret: secret, ID: cid})
	}
	// Any community/server update invalidates the cached admission for this
	// scope. A later successful full list is required before a new dial.
	if c.peerListOK == nil {
		c.peerListOK = make(map[string]bool)
	}
	c.peerListOK[cid] = false
	c.configGeneration++
	return nil
}

// storeCommunityConfigForGeneration applies an imported community only if no
// other configuration operation has changed the generation during its network
// request. This prevents a late invitation from resurrecting a left community.
func (c *Client) storeCommunityConfigForGeneration(name, secret, cid, server string, generation uint64) error {
	c.mu.Lock()
	if c.configGeneration != generation {
		c.mu.Unlock()
		return fmt.Errorf("community configuration changed")
	}
	err := c.storeCommunityConfigLocked(name, secret, cid, server)
	c.mu.Unlock()
	if err != nil {
		return err
	}
	return c.saveConfig()
}

// createCommunityOnServer registers a new community without sending its secret.
func (c *Client) createCommunityOnServer(cid string, communityKey *protocol.CommunityKey) error {
	c.mu.RLock()
	server := c.config.ServerURL
	c.mu.RUnlock()
	return c.createCommunityOnServerAt(server, cid, communityKey)
}

// createCommunityOnServerAt registers a community on an explicit server. It is
// used by invitation import, where the server must be selected before joining.
func (c *Client) createCommunityOnServerAt(server, cid string, communityKey *protocol.CommunityKey) error {
	challenge, err := c.fetchCreateChallenge(server)
	if err != nil {
		return err
	}
	log.Printf("solving PoW for community %s (difficulty %d, this takes several seconds)...", shortID(cid), protocol.PowDifficulty)
	nonce := solvePoW(challenge, protocol.PowDifficulty)
	log.Printf("PoW solved")
	canonicalKey := base64.StdEncoding.EncodeToString(communityKey.PublicKey)
	ts := time.Now().Unix()
	sig := c.identity.Sign(cid, c.identity.ID, ts, []byte("create|"+canonicalKey))
	body := map[string]any{
		"community_id":         cid,
		"community_public_key": canonicalKey,
		"peer_id":              c.identity.ID,
		"timestamp":            ts,
		"signature":            base64.StdEncoding.EncodeToString(sig),
		"public_key":           base64.StdEncoding.EncodeToString(c.identity.PublicKey),
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, server+"/v1/community/create", bytes.NewReader(b))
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
	if resp.StatusCode == http.StatusConflict {
		return errCreateCommunityExists
	}
	if resp.StatusCode == http.StatusForbidden {
		return errCreateCommunityForbidden
	}
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("server rejected: %s", strings.TrimSpace(string(msg)))
	}
	return nil
}

// migrateCommunityOnServer rotates a legacy community key as its creator on the
// same server snapshot used for the presence that requested the migration.
func (c *Client) migrateCommunityOnServer(cid string, communityKey *protocol.CommunityKey, server string) error {
	canonicalKey := base64.StdEncoding.EncodeToString(communityKey.PublicKey)
	ts := time.Now().Unix()
	sig := c.identity.Sign(cid, c.identity.ID, ts, []byte("migrate|"+canonicalKey))
	body := map[string]any{
		"community_id":         cid,
		"community_public_key": canonicalKey,
		"peer_id":              c.identity.ID,
		"timestamp":            ts,
		"signature":            base64.StdEncoding.EncodeToString(sig),
		"public_key":           base64.StdEncoding.EncodeToString(c.identity.PublicKey),
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, server+"/v1/community/migrate", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("server unreachable: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("community migration rejected: %s", strings.TrimSpace(string(msg)))
	}
	return nil
}

// joinCommunity proves possession of the secret through a signed presence.
func (c *Client) joinCommunity(name, secret, cid string, communityKey *protocol.CommunityKey) error {
	c.mu.RLock()
	server := c.config.ServerURL
	endpoint := advertisedListenAddr(c.config.ListenAddr)
	publicEndpoint := c.config.PublicEndpoint
	nickname := c.config.Nickname
	c.mu.RUnlock()
	reply, err := c.joinCommunityWithSettings(server, endpoint, publicEndpoint, nickname, name, secret, cid, communityKey)
	if err != nil {
		return err
	}
	if err := c.storeCommunity(name, secret, cid); err != nil {
		return err
	}
	c.noteServerVersion(reply.Version)
	return nil
}

// joinCommunityWithSettings performs the signed presence against an explicit
// server without changing the local community configuration. Invitation import
// uses it so the network operation and the subsequent server switch agree.
func (c *Client) joinCommunityWithSettings(server, endpoint, publicEndpoint, nickname, name, secret, cid string, communityKey *protocol.CommunityKey) (client.PresenceReply, error) {
	reply, err := client.SendPresence(server, cid, endpoint, publicEndpoint, nickname, c.identity, secret)
	if errors.Is(err, client.ErrCommunityMigration) {
		if migrateErr := c.migrateCommunityOnServer(cid, communityKey, server); migrateErr != nil {
			return client.PresenceReply{}, migrateErr
		}
		reply, err = client.SendPresence(server, cid, endpoint, publicEndpoint, nickname, c.identity, secret)
	}
	return reply, err
}

// addCommunity creates a new community or joins an existing one without
// transmitting the secret to the server.
func (c *Client) addCommunity(name, secret string) error {
	return c.addCommunityWithID(name, secret, "")
}

// addCommunityWithID joins a community whose identifier is already known.
// An empty id is derived from the name and secret, which is the creation path
// and the join path before the first secret rotation.
func (c *Client) addCommunityWithID(name, secret, id string) error {
	c.mu.RLock()
	server := c.config.ServerURL
	endpoint := advertisedListenAddr(c.config.ListenAddr)
	publicEndpoint := c.config.PublicEndpoint
	nickname := c.config.Nickname
	c.mu.RUnlock()
	cid, reply, err := c.addCommunityOnServer(name, secret, id, server, endpoint, publicEndpoint, nickname)
	if err != nil {
		return err
	}
	if err := c.storeCommunity(name, secret, cid); err != nil {
		return err
	}
	c.noteServerVersion(reply.Version)
	return nil
}

// addCommunityOnServer performs the create-or-join network operation against an
// explicit server. The caller stores the community only after this succeeds, so
// invitation import can select the server before any request is sent.
func (c *Client) addCommunityOnServer(name, secret, cid, server, endpoint, publicEndpoint, nickname string) (string, client.PresenceReply, error) {
	if err := validateSecret(secret); err != nil {
		return "", client.PresenceReply{}, err
	}
	if cid == "" {
		cid = protocol.CommunityID(name, secret)
	} else if !protocol.ValidCommunityID(cid) {
		return "", client.PresenceReply{}, fmt.Errorf("identifiant de communauté invalide")
	}
	if !c.communityNameAvailable(name, cid) {
		return "", client.PresenceReply{}, fmt.Errorf("nom de communauté ambigu ou déjà utilisé")
	}
	communityKey, err := protocol.DeriveCommunityKey(cid, secret)
	if err != nil {
		return "", client.PresenceReply{}, err
	}
	err = c.createCommunityOnServerAt(server, cid, communityKey)
	if err == nil {
		return cid, client.PresenceReply{}, nil
	}
	if !errors.Is(err, errCreateCommunityExists) && !errors.Is(err, errCreateCommunityForbidden) {
		return "", client.PresenceReply{}, err
	}
	reply, err := c.joinCommunityWithSettings(server, endpoint, publicEndpoint, nickname, name, secret, cid, communityKey)
	return cid, reply, err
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
	role, roleErr := client.GetRole(server, communityID, c.identity, secret)
	// The role read is only needed for the creator's wall notice. It requires
	// fresh presence, so a banned or expired peer must still be able to leave.
	// The signed leave request below remains authoritative and can fail safely.
	if roleErr == nil && role == "creator" {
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
		// Presence never creates a community. After a server change, this
		// address has no row to leave, and repeating the request only adds
		// authentication failures. Forget the local copy so the client stops
		// announcing it. Any other refusal keeps the community.
		if !communityMissingOnServer(err) {
			return err
		}
	}
	c.forgetCommunity(communityID, name)
	return nil
}

// communityMissingOnServer reports a leave refused because this server has
// no approved community for the signed request.
func communityMissingOnServer(err error) bool {
	status, ok := client.HTTPStatus(err)
	return ok && status == http.StatusBadRequest && err.Error() == "community not found"
}

// forgetCommunity removes a community from this client: config, restricted shares, and local wall.
// A peer connection stays up when that peer is still a member of another joined community.
func (c *Client) forgetCommunity(id, name string) {
	// Community-item mutations use the same edit lock as leave. This prevents a
	// late create/action response from being published after the scope is gone.
	c.communityItemEditMu.Lock()
	defer c.communityItemEditMu.Unlock()
	// Wall downloads, uploads, and local edits use these locks in the same
	// order. Waiting here ensures that no late response can repopulate the wall
	// after its configuration and file have been removed.
	c.wallSyncMu.Lock()
	c.wallFlush.Lock()
	c.downloadWriteMu.Lock()
	c.mu.Lock()
	beforeShares := append([]SharedDir(nil), c.config.SharedDirs...)
	communities := append([]CommunityConfig(nil), c.config.Communities...)
	kept := make([]CommunityConfig, 0, len(c.config.Communities))
	removed := false
	for _, comm := range c.config.Communities {
		if comm.ID == id {
			removed = true
			continue
		}
		kept = append(kept, comm)
	}
	c.config.Communities = kept
	if removed {
		// Invalidate every request signed from the old configuration. In
		// particular, a leave/rejoin with identical text must not reuse an old
		// response cursor or late moderator/hook response.
		c.configGeneration++
	}
	// Workflow tokens are as sensitive as the community secret. Remove both
	// their persisted values and the in-memory pull state, including legacy
	// entries keyed by a display name. Backup records are community-scoped too;
	// leaving must not leave requests or offers attached to a departed scope.
	for key := range c.config.HookTokens {
		if communityScopeMatches(communities, key, id, name) {
			delete(c.config.HookTokens, key)
		}
	}
	for key := range c.hookOn {
		if communityScopeMatches(communities, key, id, name) {
			delete(c.hookOn, key)
		}
	}
	offers := c.config.BackupOffers[:0]
	for _, offer := range c.config.BackupOffers {
		if !communityScopeMatches(communities, offer.Community, id, name) {
			offers = append(offers, offer)
		}
	}
	c.config.BackupOffers = offers
	jobs := c.config.BackupJobs[:0]
	for _, job := range c.config.BackupJobs {
		if !communityScopeMatches(communities, job.Community, id, name) {
			jobs = append(jobs, job)
		}
	}
	c.config.BackupJobs = jobs
	dirs := make([]SharedDir, 0, len(c.config.SharedDirs))
	for _, sd := range c.config.SharedDirs {
		remove := sd.Community == id
		if !remove && sd.Community != "" {
			scopeID, ok := canonicalCommunityScope(communities, sd.Community)
			remove = ok && scopeID == id
		}
		if remove {
			continue
		}
		dirs = append(dirs, sd)
	}
	c.config.SharedDirs = dirs
	c.purgeIndexForShareChangeLocked(beforeShares)
	// A search may contain actionable hits from the community being left.
	// Invalidate its generation and remove both results and cached network
	// indexes so a late refresh cannot make them visible again.
	c.searchGeneration++
	c.searchQuery = ""
	c.searchKind = ""
	c.searchUntil = time.Time{}
	delete(c.searchResults, "latest")
	delete(c.networkIdx, id)
	delete(c.networkIdxAt, id)
	delete(c.peers, id)
	delete(c.knownPeers, id)
	delete(c.knownMembers, id)
	delete(c.directoryEpoch, id)
	c.clearDirectoryLiveLocked(id)
	delete(c.peerMiss, id)
	delete(c.peerListOK, id)
	delete(c.admissionRefreshAt, id)
	delete(c.chat, id)
	delete(c.relayMode, id)
	delete(c.signalWait, id)
	delete(c.signalBusy, id)
	for key := range c.indexRefreshAt {
		if strings.HasPrefix(key, id+"|") || strings.Contains(key, "\x00"+id+"\x00") {
			delete(c.indexRefreshAt, key)
		}
	}
	for key := range c.dialing {
		if strings.HasPrefix(key, id+"|") {
			delete(c.dialing, key)
		}
	}
	for key := range c.dialRetryAt {
		if strings.HasPrefix(key, id+"|") {
			delete(c.dialRetryAt, key)
		}
	}
	for key := range c.directClosedAt {
		if strings.HasPrefix(key, id+"|") {
			delete(c.directClosedAt, key)
		}
	}
	for key := range c.directStop {
		if strings.HasPrefix(key, id+"|") {
			delete(c.directStop, key)
		}
	}
	// Private threads are tagged with their owning community. Remove the
	// departed community's messages instead of leaving them visible in the
	// global PM map after the room itself has been deleted.
	for peerID, messages := range c.pm {
		kept := messages[:0]
		for _, message := range messages {
			if message.CommunityID != id {
				kept = append(kept, message)
			}
		}
		if len(kept) == 0 {
			delete(c.pm, peerID)
		} else {
			c.pm[peerID] = kept
		}
	}
	c.clearWallStateLocked(id)
	for scope := range c.communityItems {
		if scope.Community == id {
			delete(c.communityItems, scope)
			delete(c.communityItemCounts, scope)
			delete(c.communityItemVotes, scope)
			delete(c.communityItemReactions, scope)
			delete(c.communityItemReports, scope)
			delete(c.communityItemArchiveLoaded, scope)
		}
	}
	c.clearCommunityItemSyncLocked(id)
	c.sawWallRev = len(c.wallAnnounced) > 0
	c.sawSignalHint = len(c.signalWait) > 0
	keptDeliveries := c.chatOutbox[:0]
	for _, delivery := range c.chatOutbox {
		if !communityScopeMatches(communities, delivery.CommunityID, id, name) {
			keptDeliveries = append(keptDeliveries, delivery)
		}
	}
	c.chatOutbox = keptDeliveries
	for key := range c.seenDeliveries {
		if strings.HasPrefix(key, id+"|") {
			delete(c.seenDeliveries, key)
		}
	}
	if c.creatorOf != nil {
		delete(c.creatorOf, id)
	}
	delete(c.modPolicy, id)
	delete(c.secretRotateDue, id)
	delete(c.wordFilter, id)
	c.moderator = false
	for _, yes := range c.creatorOf {
		if yes {
			c.moderator = true
			break
		}
	}
	downloadPaths := c.retireCommunityDownloadsLocked(id)
	c.revokeInvalidUploadsLocked()
	// Keep the wall file removal in the same critical section as the state
	// cleanup. saveWall takes c.mu while writing, so a late writer cannot recreate
	// the file between these two operations.
	_ = os.Remove(c.wallPath(id))
	c.mu.Unlock()
	c.clearVoiceCommunity(id)
	for _, path := range downloadPaths {
		_ = os.Remove(path)
	}
	c.downloadWriteMu.Unlock()
	c.wallFlush.Unlock()
	c.wallSyncMu.Unlock()
	if err := c.persistChatOutbox(); err != nil {
		log.Printf("save pending chat messages: %v", err)
	}
	if removed {
		if err := c.saveKnownPeers(); err != nil {
			log.Printf("save known peers: %v", err)
		}
		if err := c.saveKnownMembers(); err != nil {
			log.Printf("save known members: %v", err)
		}
		if err := c.saveDirectoryEpoch(); err != nil {
			log.Printf("save directory epoch: %v", err)
		}
	}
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
// The scope is resolved while holding c.mu so a concurrent leave cannot attach
// a new offer to a community that is no longer joined.
func (c *Client) offerBackup(community string, quotaGB int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	resolved, ok := canonicalCommunityScope(c.config.Communities, community)
	if !ok || resolved == "" {
		return fmt.Errorf("communauté inconnue")
	}
	community = resolved
	for i, o := range c.config.BackupOffers {
		if o.Community == community {
			c.config.BackupOffers[i].QuotaGB = quotaGB
			return c.writeConfig()
		}
	}
	c.config.BackupOffers = append(c.config.BackupOffers, BackupOffer{
		Community: community,
		QuotaGB:   quotaGB,
	})
	if err := c.writeConfig(); err != nil {
		return err
	}
	log.Printf("[experimental] backup offer: %d GB for %s", quotaGB, community)
	return nil
}

// requestBackup (experimental) marks a directory to be backed up on the community.
// Ordinary shared directories are not eligible. The shared-directory check and
// the append share the same lock as configuration changes and community leave.
func (c *Client) requestBackup(path, community string) error {
	if path == "" {
		return fmt.Errorf("chemin vide")
	}
	c.mu.Lock()
	resolved, ok := canonicalCommunityScope(c.config.Communities, community)
	if !ok || resolved == "" {
		c.mu.Unlock()
		return fmt.Errorf("communauté inconnue")
	}
	community = resolved
	// Refuse if path is already a shared dir. This read must be protected:
	// addSharedDir, removeSharedDir, and forgetCommunity mutate the same slice.
	for _, sd := range c.config.SharedDirs {
		if sd.Path == path {
			c.mu.Unlock()
			return fmt.Errorf("shared directories cannot be backed up")
		}
	}
	c.config.BackupJobs = append(c.config.BackupJobs, BackupJob{
		Path:      path,
		Community: community,
		Status:    "pending",
	})
	c.mu.Unlock()
	if err := c.saveConfig(); err != nil {
		return err
	}
	log.Printf("[experimental] backup requested: %s → %s", path, community)
	return nil
}

// addSharedDir shares a directory, optionally limited to one community, and refreshes the index.
// A system tree, the volume root, another account, and the configuration directory
// are refused. The account itself is stored only when confirm is true.
// The stored path is the resolved one, so a later index does not follow a
// symlink back into a refused tree. A root can have only one scope: duplicate
// roots would make the wire-format relative names ambiguous and abort indexing.
func (c *Client) addSharedDir(path, community string, confirm bool) error {
	if !c.filesAllowed() {
		return fmt.Errorf("recherche et partage de fichiers désactivés")
	}
	clean, err := classifyShare(path)
	if err != nil && (!errors.Is(err, errShareConfirm) || !confirm) {
		return err
	}
	c.mu.Lock()
	if community != "" {
		resolved, ok := canonicalCommunityScope(c.config.Communities, community)
		if !ok || resolved == "" {
			c.mu.Unlock()
			return fmt.Errorf("communauté ambiguë ou inconnue")
		}
		community = resolved
	}
	for _, sd := range c.config.SharedDirs {
		if sameDir(sd.Path, clean) {
			c.mu.Unlock()
			return fmt.Errorf("dossier déjà partagé")
		}
	}
	delete(c.invalidShares, clean)
	c.config.SharedDirs = append(c.config.SharedDirs, SharedDir{
		Path:      clean,
		Community: community, // empty = all; non-empty values are canonical IDs
	})
	if community == "" && sameDir(clean, c.config.DownloadDir) {
		c.config.ShareDownloads = true
	}
	c.revokeInvalidUploadsLocked()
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
	beforeShares := append([]SharedDir(nil), c.config.SharedDirs...)
	if community != "" {
		resolved, ok := canonicalCommunityScope(c.config.Communities, community)
		if !ok || resolved == "" {
			c.mu.Unlock()
			return
		}
		community = resolved
	}
	kept := make([]SharedDir, 0, len(c.config.SharedDirs))
	removed := false
	for _, sd := range c.config.SharedDirs {
		matches := sd.Path == path && sd.Community == community
		if !matches && sd.Community != "" && community != "" {
			storedID, ok := canonicalCommunityScope(c.config.Communities, sd.Community)
			matches = sd.Path == path && ok && storedID == community
		}
		if matches {
			removed = true
			continue
		}
		kept = append(kept, sd)
	}
	if !removed {
		c.mu.Unlock()
		return
	}
	c.config.SharedDirs = kept
	delete(c.invalidShares, path)
	c.purgeIndexForShareChangeLocked(beforeShares)
	if community == "" && sameDir(path, c.config.DownloadDir) {
		c.config.ShareDownloads = false
	}
	c.revokeInvalidUploadsLocked()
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
	if err := decodeJSON(r, 4096, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := c.offerBackup(req.Community, req.QuotaGB); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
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
	if err := decodeJSON(r, 4096, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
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
	if err := decodeJSON(r, 4096, &leaveReq); err != nil || leaveReq.ID == "" {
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
	if err := decodeJSON(r, 4096, &transferReq); err != nil || transferReq.Community == "" || transferReq.Target == "" {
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
		ID     string `json:"id"`
	}
	if err := decodeJSON(r, 4096, &req); err != nil || req.Name == "" || req.Secret == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := c.addCommunityWithID(req.Name, req.Secret, req.ID); err != nil {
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
	if err := decodeJSON(r, 8192, &req); err != nil || req.Dir == "" {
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
	c.mu.RLock()
	server := c.config.ServerURL
	c.mu.RUnlock()
	err := client.Moderate(server, req.Community, req.Action, req.Target, c.identity)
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
	inv := invite.New(name, secret, server, id)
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
	// Serialize with server replacement and theme refreshes. The invitation's
	// server is used for the create/join requests themselves, not installed
	// only after those requests have already run against another server.
	c.serverConfigMu.Lock()
	defer c.serverConfigMu.Unlock()
	c.templateServerMu.Lock()
	defer c.templateServerMu.Unlock()
	c.mu.RLock()
	server := strings.TrimRight(strings.TrimSpace(inv.Server), "/")
	if server == "" {
		server = c.config.ServerURL
	}
	if server != "" && !validServerURL(server) {
		http.Error(w, "adresse serveur refusée", http.StatusBadRequest)
		return
	}
	endpoint := advertisedListenAddr(c.config.ListenAddr)
	publicEndpoint := c.config.PublicEndpoint
	nickname := c.config.Nickname
	generation := c.configGeneration
	c.mu.RUnlock()
	secret, err := inv.PlainSecret()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	inviteID, err := inv.CommunityID()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	cid, reply, err := c.addCommunityOnServer(inv.Name, secret, inviteID, server, endpoint, publicEndpoint, nickname)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := c.storeCommunityConfigForGeneration(inv.Name, secret, cid, server, generation); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	c.noteServerVersion(reply.Version)
	w.WriteHeader(http.StatusNoContent)
}
