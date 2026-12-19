package main

import (
	"log"
	"time"

	"f2f/internal/client"
	"f2f/internal/files"
	"f2f/internal/index"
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
const maxNetworkFilesPerPeer = 1 << 16

// networkFile is one name from another member's encrypted index.
// Path is never kept: it is that member's folder, not a download handle.
type networkFile struct {
	PeerID string
	Meta   files.FileMeta
}

// metasForCommunity copies the files this community is allowed to see.
// A share with an empty community is visible in every community. The local
// path is removed so the encrypted copy does not publish this computer's folders.
func metasForCommunity(metas []files.FileMeta, comm CommunityConfig) []files.FileMeta {
	out := make([]files.FileMeta, 0, len(metas))
	for _, m := range metas {
		if !shareVisible(m.Community, comm.ID, comm.Name) {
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

// shareVisible reports whether a file stamped with community belongs in
// id or name. An empty stamp is shared with every community.
func shareVisible(community, id, name string) bool {
	return community == "" || community == id || (name != "" && community == name)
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
	return shareVisible(stamp, comm.ID, comm.Name)
}

// filesOfferedOn returns the local matches a peer may see on communityID.
// The local path is removed: the peer does not need this computer's folders.
func (c *Client) filesOfferedOn(communityID, query, kind string) []files.FileMeta {
	matches := c.searchLocal(query, kind)
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]files.FileMeta, 0, len(matches))
	for _, m := range matches {
		if !c.shareVisibleOn(m.Community, communityID) {
			continue
		}
		m.Path = ""
		out = append(out, m)
	}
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
			if !shareVisible(f.Meta.Community, comm.ID, comm.Name) {
				continue
			}
			if !peerHitOK(f.Meta, query, kind) {
				continue
			}
			key := f.PeerID + "\n" + f.Meta.Name + "\n" + f.Meta.Hash
			if skip[key] || taken[key] {
				continue
			}
			taken[key] = true
			out = append(out, SearchHit{
				Name:   f.Meta.Name,
				Size:   f.Meta.Size,
				Hash:   f.Meta.Hash,
				PeerID: f.PeerID,
				Seen:   true,
			})
			if len(out) == limit {
				return out
			}
		}
	}
	return out
}

// replaceSeenHits swaps the "recently seen" rows for the current search.
// Live offers and local files stay. The caller must not hold c.mu.
func (c *Client) replaceSeenHits(query, kind string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.searchQuery != query {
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
			skip[h.PeerID+"\n"+h.Name+"\n"+h.Hash] = true
		}
	}
	var self string
	if c.identity != nil {
		self = c.identity.ID
	}
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	added := collectSeenHits(c.networkIdx, comms, query, kind, self, skip, maxSearchHits)
	c.searchResults["latest"] = trimSearchResults(append(kept, added...))
	if len(added) > 0 && c.searchStatus != "slow" {
		c.searchStatus = "ok"
	}
}

// refreshNetworkIndexes downloads community indexes that are older than
// networkIndexTTL, then rebuilds the recent rows if this search is still current.
func (c *Client) refreshNetworkIndexes(query, kind string) {
	c.mu.RLock()
	if c.searchQuery != query || c.identity == nil || c.config.ServerURL == "" {
		c.mu.RUnlock()
		return
	}
	server := c.config.ServerURL
	id := c.identity
	comms := append([]CommunityConfig(nil), c.config.Communities...)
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
		if !c.networkSearchCurrent(query) {
			return
		}
		blobs, err := client.FetchFileIndex(server, comm.ID, id)
		if err != nil {
			log.Printf("index fetch %s: %v", shortID(comm.ID), err)
			c.noteNetworkIndexFailure(comm.ID)
			continue
		}
		files := decodeNetworkIndex(comm, blobs)
		c.mu.Lock()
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
		c.replaceSeenHits(query, kind)
	}
}

// networkSearchCurrent reports whether query is still the search on screen.
func (c *Client) networkSearchCurrent(query string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.searchQuery == query
}

// noteNetworkIndexFailure delays the next download of one community.
// The previous snapshot, if any, stays in use.
func (c *Client) noteNetworkIndexFailure(cid string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.networkIdxAt == nil {
		c.networkIdxAt = make(map[string]time.Time)
	}
	c.networkIdxAt[cid] = time.Now().Add(-networkIndexTTL + networkIndexRetry)
}

// decodeNetworkIndex decrypts one community's blobs into file names.
// A blob that does not open with the community secret is skipped.
func decodeNetworkIndex(comm CommunityConfig, blobs map[string][]byte) []networkFile {
	var out []networkFile
	for peerID, blob := range blobs {
		metas, err := index.DecryptFileIndex(comm.Secret, blob)
		if err != nil {
			continue
		}
		if len(metas) > maxNetworkFilesPerPeer {
			metas = metas[:maxNetworkFilesPerPeer]
		}
		for _, m := range metas {
			if !shareVisible(m.Community, comm.ID, comm.Name) {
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
