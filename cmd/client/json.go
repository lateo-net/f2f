package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// decodeJSON reads one complete JSON value from a request body of at most max
// bytes. It rejects both a longer body and any trailing non-whitespace data, so
// a valid prefix cannot hide a second value or an oversized request.
func decodeJSON(r *http.Request, max int64, dst any) error {
	if max <= 0 {
		return fmt.Errorf("invalid JSON body limit")
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, max+1))
	if err != nil {
		return err
	}
	if int64(len(b)) > max {
		return fmt.Errorf("request body exceeds %d bytes", max)
	}
	// Unmarshal consumes the complete bounded buffer, unlike a single Decoder
	// call, so trailing data and a second JSON value are rejected as well.
	return json.Unmarshal(b, dst)
}

// canonicalCommunityScope resolves a stored community key without guessing
// when identifiers and display names collide. Empty means every community.
// A unique legacy display name is accepted, but an ambiguous name, duplicate
// identifier, or name/ID collision is refused so it cannot select another
// community's scope.
func canonicalCommunityScope(comms []CommunityConfig, key string) (string, bool) {
	if key == "" {
		return "", true
	}
	var byID, byName CommunityConfig
	idMatches, nameMatches := 0, 0
	for _, comm := range comms {
		if comm.ID == key {
			byID = comm
			idMatches++
		}
		if comm.Name == key {
			byName = comm
			nameMatches++
		}
	}
	if idMatches == 1 && (nameMatches == 0 || (nameMatches == 1 && byName.ID == byID.ID)) {
		return byID.ID, true
	}
	if idMatches == 0 && nameMatches == 1 {
		targetMatches := 0
		for _, comm := range comms {
			if comm.ID == byName.ID {
				targetMatches++
			}
		}
		if targetMatches == 1 {
			return byName.ID, true
		}
	}
	return "", false
}

// communityScopeMatches reports whether a stored community key belongs to the
// community being removed. It accepts the canonical ID and an unambiguous
// legacy display name, but never guesses when two communities share a key.
func communityScopeMatches(comms []CommunityConfig, stored, id, name string) bool {
	if stored == id || (name != "" && stored == name) {
		return true
	}
	resolved, ok := canonicalCommunityScope(comms, stored)
	return ok && resolved != "" && resolved == id
}

// communityByID finds a joined community by its identifier. Duplicate
// identifiers are rejected instead of silently selecting the first row.
// The caller holds c.mu.
func (c *Client) communityByID(id string) (CommunityConfig, bool) {
	var found CommunityConfig
	matches := 0
	for _, comm := range c.config.Communities {
		if comm.ID == id {
			found = comm
			matches++
		}
	}
	return found, matches == 1
}

// communityByIDOrName finds a joined community by identifier or unique legacy
// display name. Ambiguous identifiers and names are refused. The caller holds
// c.mu.
func (c *Client) communityByIDOrName(key string) (CommunityConfig, bool) {
	id, ok := canonicalCommunityScope(c.config.Communities, key)
	if !ok || id == "" {
		return CommunityConfig{}, false
	}
	return c.communityByID(id)
}

// sameCommunityConfigSnapshot compares the community list used to sign a
// request with the list currently installed. Order matters because a refresh
// snapshot and its configuration are consumed as one unit.
func sameCommunityConfigSnapshot(a, b []CommunityConfig) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// communityRequestCurrentLocked reports whether a request for one community
// still belongs to the same server and configuration generation. The caller
// holds c.mu; checking here makes the response-and-write step atomic with
// leave, rejoin, and server changes.
func (c *Client) communityRequestCurrentLocked(comm CommunityConfig, server string, generation uint64) bool {
	current, joined := c.communityByID(comm.ID)
	return generation == c.configGeneration && joined &&
		current.Name == comm.Name && current.Secret == comm.Secret &&
		c.config.ServerURL == server
}

// communitySnapshotCurrentLocked reports whether a multi-community refresh
// still belongs to its original configuration snapshot. The caller holds c.mu.
func (c *Client) communitySnapshotCurrentLocked(comms []CommunityConfig, server string, generation uint64) bool {
	return generation == c.configGeneration && c.config.ServerURL == server &&
		sameCommunityConfigSnapshot(c.config.Communities, comms)
}

// invalidateServerStateLocked drops cached network results and throttles when
// the server changes. It also invalidates every cached admission: a list from
// the old server must not authorize a new direct session on the new one. The
// caller holds c.mu; the generation is bumped by the caller so in-flight
// requests from the old server are rejected as well.
func (c *Client) invalidateServerStateLocked() {
	for communityID := range c.peerListOK {
		c.peerListOK[communityID] = false
	}
	c.searchGeneration++
	c.searchQuery = ""
	c.searchKind = ""
	c.searchUntil = time.Time{}
	c.searchStatus = ""
	c.searchResults = make(map[string][]SearchHit)
	c.searchPeerGeneration = make(map[string]uint64)
	c.searchSeen = make(map[string]time.Time)
	c.lastUISearch = time.Time{}
	c.networkIdx = make(map[string][]networkFile)
	c.networkIdxAt = make(map[string]time.Time)
	c.indexRefreshAt = make(map[string]time.Time)
	c.peerListAt = make(map[string]time.Time)
	c.serverSeenAt = time.Time{}
	c.serverOutageSince = time.Time{}
	c.serverSight = make(map[string]map[string]time.Time)
	c.clearServerReturnLocked()
}
