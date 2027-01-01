package main

import (
	"log"
	"time"

	"f2f/internal/client"
	"f2f/internal/files"
)

// networkIndexTTL is how long a decrypted server index is reused.
// A search still asks connected peers at once. The server copy is the
// recent snapshot and is not downloaded again on every keystroke.
const networkIndexTTL = 60 * time.Second

// networkIndexRetry is how long to wait after a failed download before
// asking the server again. The index route allows two requests a second.
const networkIndexRetry = 16 * time.Second

// maxNetworkFilesPerPeer bounds one member's decrypted list so a huge
// blob cannot fill this process. The extra names are dropped.
const maxNetworkFilesPerPeer = 1 << 17

// networkFile is one name from another member's encrypted index.
// Path is never kept: it is that member's folder, not a download handle.
type networkFile struct {
	PeerID string
	Meta   files.FileMeta
}

// metasForCommunity copies the files this community is allowed to see.
// A share with an empty community is visible in every community. The complete
// community list is supplied so legacy name stamps cannot become ambiguous.
// The local path is removed so the encrypted copy does not publish folders.
func metasForCommunity(metas []files.FileMeta, comm CommunityConfig, comms []CommunityConfig) []files.FileMeta {
	out := make([]files.FileMeta, 0, len(metas))
	for _, m := range metas {
		if !shareVisible(m.Community, comm, comms) {
			continue
		}
		// A stale local row must not be encrypted into the published index.
		if files.SensitiveMeta(m.Name, m) {
			continue
		}
		m.Path = ""
		out = append(out, m)
	}
	return out
}

// shareVisible reports whether a file stamp belongs to comm. Empty stamps are
// shared with every community; a non-empty stamp must resolve uniquely to
// comm's canonical identifier. This rejects duplicate names and name/ID
// collisions instead of exposing a file to the wrong community.
func shareVisible(stamp string, comm CommunityConfig, comms []CommunityConfig) bool {
	matches := 0
	for _, other := range comms {
		if other.ID == comm.ID {
			matches++
		}
	}
	if matches != 1 {
		return false
	}
	if stamp == "" {
		return true
	}
	resolved, ok := canonicalCommunityScope(comms, stamp)
	return ok && resolved == comm.ID
}

// shareVisibleOn reports whether a file stamped with stamp may be offered
// on a session opened for communityID. The caller holds c.mu.
func (c *Client) shareVisibleOn(stamp, communityID string) bool {
	if communityID == "" {
		return false
	}
	comm, ok := c.communityByID(communityID)
	if !ok {
		return false
	}
	return shareVisible(stamp, comm, c.config.Communities)
}

// filesOfferedOn returns the local matches a peer may see on communityID.
// The local path is removed: the peer does not need this computer's folders.
func (c *Client) filesOfferedOn(communityID, query, kind string) []files.FileMeta {
	matches := c.searchLocal(query, kind)
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]files.FileMeta, 0, len(matches))
	for _, m := range matches {
		// The index may have been paused while a share was removed or moved
		// to another community. Recheck the current configuration before
		// publishing the name and hash; GET performs the filesystem recheck.
		if _, _, ok := c.shareForMetaLocked(m); !ok {
			continue
		}
		if !c.shareVisibleOn(m.Community, communityID) {
			continue
		}
		out = append(out, m)
	}
	out = collapseSameHash(c.sharedDirsForIndexLocked(), out)
	for i := range out {
		out[i].Path = ""
	}
	sortOfferedFiles(out)
	return out
}

// collectSeenHits filters decrypted indexes down to files that match the
// search. skip holds peer, name and hash keys already offered live, so the
// same file is not listed twice. self is this client and is never a source.
func collectSeenHits(byCommunity map[string][]networkFile, comms []CommunityConfig, query, kind, self string, skip map[string]bool, limit int) []SearchHit {
	if limit <= 0 {
		return nil
	}
	var out []SearchHit
	taken := make(map[string]bool, limit)
	for _, comm := range comms {
		for _, f := range byCommunity[comm.ID] {
			if f.PeerID == "" || f.PeerID == self {
				continue
			}
			if !shareVisible(f.Meta.Community, comm, comms) {
				continue
			}
			if !peerHitOK(f.Meta, query, kind) {
				continue
			}
			key := comm.ID + "\n" + f.PeerID + "\n" + f.Meta.Name + "\n" + f.Meta.Hash
			hashKey := comm.ID + "\n" + f.PeerID + "\n" + f.Meta.Hash
			if skip[key] || (f.Meta.Hash != "" && skip[hashKey]) || taken[key] {
				continue
			}
			taken[key] = true
			out = append(out, SearchHit{
				CommunityID: comm.ID,
				Name:        f.Meta.Name,
				Size:        f.Meta.Size,
				Hash:        f.Meta.Hash,
				PeerID:      f.PeerID,
				Seen:        true,
			})
		}
	}
	// Order before the cap so the kept names do not depend on index order.
	sortSearchHitsForUI(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// replaceSeenHits swaps the "recently seen" rows for the current search using
// the configuration snapshot captured at the call site.
func (c *Client) replaceSeenHits(query, kind string, generation uint64) {
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	configGeneration := c.configGeneration
	c.mu.RUnlock()
	c.replaceSeenHitsForConfig(query, kind, generation, comms, server, configGeneration)
}

// replaceSeenHitsForConfig swaps seen rows only if the complete configuration
// snapshot is still current. Live offers and local files stay; stale snapshots
// cannot be installed after a server change or leave/rejoin.
func (c *Client) replaceSeenHitsForConfig(query, kind string, generation uint64, comms []CommunityConfig, server string, configGeneration uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.searchGeneration != generation || c.searchQuery != query || c.searchKind != kind ||
		!c.communitySnapshotCurrentLocked(comms, server, configGeneration) {
		return
	}
	prev := c.searchResults["latest"]
	kept := make([]SearchHit, 0, len(prev))
	skip := make(map[string]bool)
	for _, h := range prev {
		if h.Seen {
			continue
		}
		kept = append(kept, h)
		if !h.Local && h.PeerID != "" {
			skip[h.CommunityID+"\n"+h.PeerID+"\n"+h.Name+"\n"+h.Hash] = true
			if h.Hash != "" {
				skip[h.CommunityID+"\n"+h.PeerID+"\n"+h.Hash] = true
			}
		}
	}
	var self string
	if c.identity != nil {
		self = c.identity.ID
	}
	added := collectSeenHits(c.networkIdx, comms, query, kind, self, skip, maxSearchHits)
	c.searchResults["latest"] = trimSearchResults(append(kept, added...))
	if len(added) > 0 && c.searchStatus != "slow" {
		c.searchStatus = "ok"
	}
}

// refreshNetworkIndexes downloads community indexes that are older than
// networkIndexTTL, then rebuilds the recent rows if this search is still current.
func (c *Client) refreshNetworkIndexes(query, kind string, generation uint64) {
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	configGeneration := c.configGeneration
	c.mu.RUnlock()
	c.refreshNetworkIndexesForConfig(query, kind, generation, comms, server, configGeneration)
}

// refreshNetworkIndexesForConfig binds every fetch, failure note, cache install,
// and seen-hit replacement to the exact configuration snapshot that started it.
func (c *Client) refreshNetworkIndexesForConfig(query, kind string, generation uint64, comms []CommunityConfig, server string, configGeneration uint64) {
	if !c.filesAllowed() || !c.serverWorkAllowed() {
		return
	}
	c.mu.RLock()
	if c.searchGeneration != generation || c.searchQuery != query || c.searchKind != kind || c.identity == nil || server == "" ||
		!c.communitySnapshotCurrentLocked(comms, server, configGeneration) {
		c.mu.RUnlock()
		return
	}
	id := c.identity
	var stale []CommunityConfig
	now := time.Now()
	for _, comm := range comms {
		if comm.ID == "" || comm.Secret == "" {
			continue
		}
		if now.Sub(c.networkIdxAt[comm.ID]) < networkIndexTTL {
			continue
		}
		stale = append(stale, comm)
	}
	c.mu.RUnlock()

	for _, comm := range stale {
		if !c.networkSearchCurrent(query, kind, generation) {
			return
		}
		c.mu.RLock()
		configCurrent := c.communitySnapshotCurrentLocked(comms, server, configGeneration)
		c.mu.RUnlock()
		if !configCurrent {
			return
		}
		blobs, err := client.FetchFileIndex(server, comm.ID, id, comm.Secret, c.indexDownloadLimit())
		if err != nil {
			log.Printf("index fetch %s: %v", shortID(comm.ID), err)
			c.mu.Lock()
			if c.communitySnapshotCurrentLocked(comms, server, configGeneration) {
				c.noteNetworkIndexFailureLocked(comm.ID)
			}
			c.mu.Unlock()
			continue
		}
		files := decodeNetworkIndex(comm, blobs, comms)
		c.mu.Lock()
		// The fetch can outlive this search or the configuration itself. Do not
		// overwrite a newer snapshot or resurrect a departed community's cache.
		if c.searchGeneration != generation || c.searchQuery != query || c.searchKind != kind ||
			!c.communitySnapshotCurrentLocked(comms, server, configGeneration) {
			c.mu.Unlock()
			return
		}
		current, stillJoined := c.communityByID(comm.ID)
		if !stillJoined || current != comm {
			c.mu.Unlock()
			continue
		}
		if c.networkIdx == nil {
			c.networkIdx = make(map[string][]networkFile)
		}
		if c.networkIdxAt == nil {
			c.networkIdxAt = make(map[string]time.Time)
		}
		c.networkIdx[comm.ID] = files
		c.networkIdxAt[comm.ID] = time.Now()
		c.mu.Unlock()
		log.Printf("network index %s: %d files", shortID(comm.ID), len(files))
		c.replaceSeenHitsForConfig(query, kind, generation, comms, server, configGeneration)
	}
}

// networkSearchCurrent reports whether query, kind, and generation are still
// the search on screen. The generation prevents an older asynchronous refresh
// from appending results after a newer search with the same text.
func (c *Client) networkSearchCurrent(query, kind string, generation uint64) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.searchGeneration == generation && c.searchQuery == query && c.searchKind == kind
}

// noteNetworkIndexFailure delays the next download of one community.
// The previous snapshot, if any, stays in use.
func (c *Client) noteNetworkIndexFailure(cid string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.noteNetworkIndexFailureLocked(cid)
}

// noteNetworkIndexFailureLocked updates the retry time while c.mu is held.
func (c *Client) noteNetworkIndexFailureLocked(cid string) {
	if c.networkIdxAt == nil {
		c.networkIdxAt = make(map[string]time.Time)
	}
	c.networkIdxAt[cid] = time.Now().Add(-networkIndexTTL + networkIndexRetry)
}

// decodeNetworkIndex decrypts one community's blobs into file names.
// A blob that does not open with the community secret is skipped.
func decodeNetworkIndex(comm CommunityConfig, blobs map[string][]byte, comms []CommunityConfig) []networkFile {
	var out []networkFile
	for peerID, blob := range blobs {
		metas, err := decryptIndexSecrets(comm, blob)
		if err != nil {
			continue
		}
		if len(metas) > maxNetworkFilesPerPeer {
			log.Printf("network index %s: %d files kept from %s", shortID(comm.ID), maxNetworkFilesPerPeer, shortID(peerID))
			metas = metas[:maxNetworkFilesPerPeer]
		}
		for _, m := range metas {
			if !shareVisible(m.Community, comm, comms) {
				continue
			}
			// Drop the name before it can reach the recent-results list.
			// Path is checked first: an older client may still have sent one.
			if files.SensitiveMeta(m.Name, m) {
				continue
			}
			m.Path = ""
			out = append(out, networkFile{PeerID: peerID, Meta: m})
		}
	}
	return out
}

// shortID returns a log-safe prefix. Short ids are kept whole.
func shortID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8]
}
