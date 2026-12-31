package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"f2f/internal/protocol"
)

const (
	// directoryOutageTTL is the longest server absence that may still admit
	// a reconnection. The planned bound is 48 hours.
	directoryOutageTTL = 48 * time.Hour
	// directoryShare is the planned election fraction: about one peer in eight.
	directoryShare = 8
	// directoryMin is the smallest directory set for a non-empty community.
	directoryMin = 1
	// directoryMax caps elected directories so a large community does not
	// appoint dozens of announcers.
	directoryMax = 8
	// directoryPresenceTTL matches the server presence lifetime.
	directoryPresenceTTL = 128 * time.Second
	// directoryFrameMax bounds one directory frame.
	directoryFrameMax = 64 << 10
	// directoryRecordMax bounds peers listed in one directory view.
	directoryRecordMax = 256
	// directoryQueryGap is the shortest interval between accepted directory queries.
	directoryQueryGap     = 8 * time.Second
	directoryEpochHeader  = "F2FDE1"
	directoryEpochAAD     = "f2f directory epoch v1"
	directoryEpochFile    = "directory-epoch.enc"
	maxDirectoryEpochFile = 1 << 20
)

// directoryEpochPeer is one member of the last successful server list.
type directoryEpochPeer struct {
	PeerID         string `json:"peer_id"`
	Endpoint       string `json:"endpoint,omitempty"`
	PublicEndpoint string `json:"public_endpoint,omitempty"`
	PublicIP       string `json:"public_ip,omitempty"`
	Name           string `json:"name,omitempty"`
	LastSeen       int64  `json:"last_seen,omitempty"`
	Version        string `json:"version,omitempty"`
	Compat         int    `json:"compat,omitempty"`
	CompatKnown    bool   `json:"compat_known,omitempty"`
}

// directoryEpochDisk is the sealed last server view used only while the server is absent.
type directoryEpochDisk struct {
	ServerSeen  int64                           `json:"server_seen"`
	Communities map[string][]directoryEpochPeer `json:"communities"`
}

// directoryPresence is one peer a directory has heard from during the outage.
type directoryPresence struct {
	view  PeerView
	seen  time.Time
	vouch bool
	from  string
}

// directoryEpochKey derives the epoch-file key.
func directoryEpochKey(privateKey []byte) [32]byte {
	h := sha256.New()
	h.Write([]byte("f2f directory epoch encryption v1\x00"))
	h.Write(privateKey)
	var key [32]byte
	copy(key[:], h.Sum(nil))
	return key
}

// sealDirectoryEpoch encrypts the last server list.
func sealDirectoryEpoch(plain []byte, privateKey []byte) ([]byte, error) {
	if len(privateKey) == 0 {
		return nil, fmt.Errorf("identity key unavailable for directory epoch encryption")
	}
	key := directoryEpochKey(privateKey)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	sealed := aead.Seal(nil, nonce, plain, []byte(directoryEpochAAD))
	return append(append([]byte(directoryEpochHeader), nonce...), sealed...), nil
}

// openDirectoryEpoch authenticates the last server list.
func openDirectoryEpoch(blob, privateKey []byte) ([]byte, error) {
	if len(privateKey) == 0 || len(blob) < len(directoryEpochHeader) || string(blob[:len(directoryEpochHeader)]) != directoryEpochHeader {
		return nil, fmt.Errorf("directory epoch header is invalid")
	}
	key := directoryEpochKey(privateKey)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	start := len(directoryEpochHeader)
	if len(blob) < start+aead.NonceSize()+aead.Overhead() {
		return nil, fmt.Errorf("directory epoch file is truncated")
	}
	nonce := blob[start : start+aead.NonceSize()]
	return aead.Open(nil, nonce, blob[start+aead.NonceSize():], []byte(directoryEpochAAD))
}

// electDirectoryPeers returns the deterministic directory set for one epoch.
// The local peer is included even though the server list omits it.
func electDirectoryPeers(communityID, self string, peers []string) []string {
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		if !protocol.ValidPeerIDHash(id) || seen[id] {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	add(self)
	for _, id := range peers {
		add(id)
	}
	if len(ids) == 0 || !protocol.ValidCommunityID(communityID) {
		return nil
	}
	sort.Slice(ids, func(i, j int) bool {
		left := directoryScore(communityID, ids[i])
		right := directoryScore(communityID, ids[j])
		if left != right {
			return left < right
		}
		return ids[i] < ids[j]
	})
	want := (len(ids) + directoryShare - 1) / directoryShare
	if want < directoryMin {
		want = directoryMin
	}
	if want > directoryMax {
		want = directoryMax
	}
	if want > len(ids) {
		want = len(ids)
	}
	return append([]string(nil), ids[:want]...)
}

// directoryScore ranks one peer for directory election.
func directoryScore(communityID, peerID string) string {
	sum := sha256.Sum256([]byte(communityID + "|" + peerID))
	return hex.EncodeToString(sum[:])
}

// directoryEpochHash identifies the frozen member set cited by a directory reply.
func directoryEpochHash(communityID, self string, peers []directoryEpochPeer) string {
	ids := make([]string, 0, len(peers)+1)
	if protocol.ValidPeerIDHash(self) {
		ids = append(ids, self)
	}
	for _, peer := range peers {
		if protocol.ValidPeerIDHash(peer.PeerID) && peer.PeerID != self {
			ids = append(ids, peer.PeerID)
		}
	}
	sort.Strings(ids)
	sum := sha256.Sum256([]byte(communityID + "|" + strings.Join(ids, ",")))
	return hex.EncodeToString(sum[:])
}

// rememberServerEpochLocked stores the last successful server list.
// The caller holds c.mu.
func (c *Client) rememberServerEpochLocked(communityID string, views []PeerView, now time.Time) {
	if c.directoryEpoch == nil {
		c.directoryEpoch = make(map[string][]directoryEpochPeer)
	}
	rows := make([]directoryEpochPeer, 0, len(views))
	for _, view := range views {
		if !protocol.ValidPeerIDHash(view.PeerID) {
			continue
		}
		rows = append(rows, directoryEpochPeer{
			PeerID:         view.PeerID,
			Endpoint:       view.Endpoint,
			PublicEndpoint: view.PublicEndpoint,
			PublicIP:       view.PublicIP,
			Name:           view.Name,
			LastSeen:       view.LastSeen,
			Version:        view.Version,
			Compat:         view.Compat,
			CompatKnown:    view.CompatKnown,
		})
		c.noteKnownMemberLocked(communityID, view.PeerID, now)
	}
	c.directoryEpoch[communityID] = rows
	c.directorySeen = now
}

// directoryFallbackLocked reports whether communityID may use the peer directory.
// A fresh server list always wins. A short server silence does not open the
// directory. The caller holds c.mu.
func (c *Client) directoryFallbackLocked(communityID string, now time.Time) bool {
	if c.serverChecked.IsZero() || c.peerListOK[communityID] {
		return false
	}
	// After the server answers again, the directory stays available until a
	// fresh list has been read. The spread only delays that read.
	if c.serverOK && c.serverResumeAt.IsZero() {
		return false
	}
	if !c.serverOK && !c.serverRescueReadyLocked(now) {
		return false
	}
	if c.directorySeen.IsZero() || now.Sub(c.directorySeen) > directoryOutageTTL {
		return false
	}
	_, ok := c.directoryEpoch[communityID]
	return ok
}

// directoryNewSessionsLocked reports whether fallback may still open a session.
// After 48 hours the directory stops admitting reconnections. The caller holds c.mu.
func (c *Client) directoryNewSessionsLocked(communityID string, now time.Time) bool {
	return c.directoryFallbackLocked(communityID, now)
}

// epochContainsLocked reports whether peerID was in the frozen server list.
// The caller holds c.mu.
func (c *Client) epochContainsLocked(communityID, peerID string) bool {
	for _, peer := range c.directoryEpoch[communityID] {
		if peer.PeerID == peerID {
			return true
		}
	}
	return false
}

// localDirectoryLocked reports whether this client is an elected directory.
// The caller holds c.mu.
func (c *Client) localDirectoryLocked(communityID string) bool {
	if c.identity == nil {
		return false
	}
	for _, id := range c.electedDirectoriesLocked(communityID) {
		if id == c.identity.ID {
			return true
		}
	}
	return false
}

// electedDirectoriesLocked returns the directory peers for the frozen epoch.
// The caller holds c.mu.
func (c *Client) electedDirectoriesLocked(communityID string) []string {
	self := ""
	if c.identity != nil {
		self = c.identity.ID
	}
	ids := make([]string, 0, len(c.directoryEpoch[communityID]))
	for _, peer := range c.directoryEpoch[communityID] {
		ids = append(ids, peer.PeerID)
	}
	return electDirectoryPeers(communityID, self, ids)
}

// directoryPeerLocked reports whether peerID is an elected directory.
// The caller holds c.mu.
func (c *Client) directoryPeerLocked(communityID, peerID string) bool {
	for _, id := range c.electedDirectoriesLocked(communityID) {
		if id == peerID {
			return true
		}
	}
	return false
}

// directorySessionAllowedLocked reports whether a new direct session may open
// while the server list is not fresh. The caller holds c.mu.
func (c *Client) directorySessionAllowedLocked(peerID, communityID string, now time.Time) bool {
	if !c.directoryNewSessionsLocked(communityID, now) || peerID == "" {
		return false
	}
	if c.identity != nil && peerID == c.identity.ID {
		return false
	}
	inEpoch := c.epochContainsLocked(communityID, peerID)
	remoteDirectory := c.directoryPeerLocked(communityID, peerID)
	localDirectory := c.localDirectoryLocked(communityID)
	if inEpoch && (remoteDirectory || localDirectory) {
		return true
	}
	if !inEpoch && localDirectory && c.knownMemberLocked(communityID, peerID, now) {
		return true
	}
	return c.directoryPresenceAdmitsLocked(communityID, peerID, now)
}

// directoryPresenceAdmitsLocked reports whether directory replies currently
// present peerID. A peer outside the epoch needs a vouch quorum. The caller holds c.mu.
func (c *Client) directoryPresenceAdmitsLocked(communityID, peerID string, now time.Time) bool {
	c.expireDirectoryLocked(now)
	present := c.directoryPresent[communityID][peerID]
	if present.seen.IsZero() || now.Sub(present.seen) >= directoryPresenceTTL {
		return false
	}
	if c.epochContainsLocked(communityID, peerID) {
		return true
	}
	return present.vouch && c.directoryVouchOKLocked(communityID, peerID, now)
}

// directoryVouchOKLocked requires two directory vouches when two directories
// have answered, and one vouch when only one directory is reachable.
// The caller holds c.mu.
func (c *Client) directoryVouchOKLocked(communityID, peerID string, now time.Time) bool {
	answers := 0
	vouches := 0
	for _, id := range c.electedDirectoriesLocked(communityID) {
		reply, ok := c.directoryReplyAt[communityID][id]
		if !ok || now.Sub(reply) >= directoryPresenceTTL {
			continue
		}
		answers++
		if c.directoryVouch[communityID][id][peerID] {
			vouches++
		}
	}
	if answers >= 2 {
		return vouches >= 2
	}
	return vouches >= 1
}

// newSessionAllowedLocked reports whether a new direct session may be opened.
// The caller holds c.mu.
func (c *Client) newSessionAllowedLocked(peerID, communityID string) bool {
	if c.peerListOK[communityID] {
		return c.peerAdmittedLocked(peerID, communityID)
	}
	return c.directorySessionAllowedLocked(peerID, communityID, time.Now())
}

// expireDirectoryLocked drops stale directory presence and replies.
// The caller holds c.mu.
func (c *Client) expireDirectoryLocked(now time.Time) {
	for communityID, peers := range c.directoryPresent {
		for peerID, present := range peers {
			if now.Sub(present.seen) >= directoryPresenceTTL {
				delete(peers, peerID)
			}
		}
		if len(peers) == 0 {
			delete(c.directoryPresent, communityID)
		}
	}
	for communityID, replies := range c.directoryReplyAt {
		for peerID, at := range replies {
			if now.Sub(at) >= directoryPresenceTTL {
				delete(replies, peerID)
				delete(c.directoryVouch[communityID], peerID)
			}
		}
		if len(replies) == 0 {
			delete(c.directoryReplyAt, communityID)
		}
	}
}

// activateDirectoryFallbackLocked copies the frozen epoch into the visible
// peer list when the server is absent and the process has no current list.
// Open sessions are left intact. The caller holds c.mu.
func (c *Client) activateDirectoryFallbackLocked(now time.Time) {
	if c.serverChecked.IsZero() {
		return
	}
	for communityID, rows := range c.directoryEpoch {
		if !c.directoryFallbackLocked(communityID, now) {
			continue
		}
		if len(c.peers[communityID]) > 0 {
			continue
		}
		views := make([]PeerView, 0, len(rows))
		for _, row := range rows {
			views = append(views, PeerView{
				PeerID:         row.PeerID,
				Endpoint:       row.Endpoint,
				PublicEndpoint: row.PublicEndpoint,
				PublicIP:       row.PublicIP,
				Name:           row.Name,
				LastSeen:       row.LastSeen,
				Version:        row.Version,
				Compat:         row.Compat,
				CompatKnown:    row.CompatKnown,
				KnownEndpoints: c.knownEndpointsLocked(communityID, row.PeerID),
			})
		}
		c.peers[communityID] = views
	}
}

// saveDirectoryEpoch writes the last successful server list.
func (c *Client) saveDirectoryEpoch() error {
	c.directorySaveMu.Lock()
	defer c.directorySaveMu.Unlock()

	c.mu.RLock()
	privateKey := identityPrivateKey(c.identity)
	disk := directoryEpochDisk{
		Communities: make(map[string][]directoryEpochPeer, len(c.directoryEpoch)),
	}
	if !c.directorySeen.IsZero() {
		disk.ServerSeen = c.directorySeen.Unix()
	}
	for communityID, rows := range c.directoryEpoch {
		disk.Communities[communityID] = append([]directoryEpochPeer(nil), rows...)
	}
	c.mu.RUnlock()

	path := statePath(directoryEpochFile)
	if disk.ServerSeen == 0 || len(disk.Communities) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	plain, err := json.Marshal(disk)
	if err != nil {
		return err
	}
	blob, err := sealDirectoryEpoch(plain, privateKey)
	if err != nil {
		return err
	}
	if len(blob) > maxDirectoryEpochFile {
		return fmt.Errorf("directory epoch file is too large")
	}
	return writeKnownPeersAtomic(path, blob)
}

// loadDirectoryEpoch restores the last server list. It does not admit peers
// until a failed server probe starts the fallback.
func (c *Client) loadDirectoryEpoch() error {
	path := statePath(directoryEpochFile)
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Size() > maxDirectoryEpochFile {
		return fmt.Errorf("directory epoch file is too large")
	}
	blob, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	c.mu.RLock()
	privateKey := identityPrivateKey(c.identity)
	c.mu.RUnlock()
	plain, err := openDirectoryEpoch(blob, privateKey)
	if err != nil {
		return err
	}
	var disk directoryEpochDisk
	if err := json.Unmarshal(plain, &disk); err != nil {
		return err
	}
	if disk.ServerSeen <= 0 {
		return fmt.Errorf("directory epoch time is invalid")
	}
	loaded := make(map[string][]directoryEpochPeer)
	for communityID, rows := range disk.Communities {
		if !protocol.ValidCommunityID(communityID) {
			return fmt.Errorf("invalid directory epoch community id")
		}
		for _, row := range rows {
			if !protocol.ValidPeerIDHash(row.PeerID) {
				return fmt.Errorf("invalid directory epoch peer")
			}
			if row.Endpoint != "" && !protocol.ValidPresenceEndpoint(row.Endpoint) {
				return fmt.Errorf("invalid directory epoch endpoint")
			}
			if row.PublicEndpoint != "" && !protocol.ValidPresenceEndpoint(row.PublicEndpoint) {
				return fmt.Errorf("invalid directory epoch endpoint")
			}
		}
		loaded[communityID] = rows
	}
	c.mu.Lock()
	c.directoryEpoch = loaded
	c.directorySeen = time.Unix(disk.ServerSeen, 0)
	c.mu.Unlock()
	return nil
}

// clearDirectoryFallbackLocked drops live directory answers after the server returns
// or the community is left. The frozen epoch stays until a new server list replaces it.
// The caller holds c.mu.
func (c *Client) clearDirectoryLiveLocked(communityID string) {
	delete(c.directoryPresent, communityID)
	delete(c.directoryReplyAt, communityID)
	delete(c.directoryVouch, communityID)
	delete(c.directoryHeard, communityID)
}
