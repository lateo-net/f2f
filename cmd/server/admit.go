//go:build linux

package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/storage"

	"golang.org/x/time/rate"
)

// Generous body caps. They stop one request from allocating without bound.
// They are intentionally wide: a real wall, relay, or signal still fits.
// Tests may tighten a value and restore it.
var (
	maxWallRequest  int64 = 1 << 20
	maxWallRecord         = 700 << 10
	maxWallChain    int64 = 48 << 20
	maxWallCount          = 4096
	maxRelayBody    int64 = 2 << 20
	maxSignalBody   int64 = 256 << 10
	maxPresenceBody int64 = 16 << 10
)

// signalQueueCap is how many opaque signals one peer keeps.
// Relay writes into the same inbox and uses the same cap.
const signalQueueCap = 32

// existingCommunity returns the in-memory community, or nil when nobody
// has announced presence since this process started. It does not create one.
func (s *Server) existingCommunity(cid string) *Community {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.communities[cid]
}

// currentCommunityMember reports whether peerID is currently present and not
// banned in the loaded community. It is used by moderator-only write routes;
// self-leave deliberately does not use this check.
func (s *Server) currentCommunityMember(cid, peerID string) bool {
	c := s.existingCommunity(cid)
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return !c.banned[peerID] && peerPresenceCurrent(c.peers[peerID], time.Now().Unix())
}

// peerPresenceCurrent reports whether a peer record is still inside the
// presence TTL. The caller must hold the community lock for reading or writing.
func peerPresenceCurrent(p *PeerInfo, now int64) bool {
	return p != nil && p.LastSeen >= now-presenceTTL
}

// activePeerCountLocked counts only peers whose presence has not expired.
// The caller must hold c.mu for reading or writing; capacity decisions use this
// count while holding the same lock as the admission mutation.
func activePeerCountLocked(c *Community, now int64) int {
	count := 0
	for _, p := range c.peers {
		if peerPresenceCurrent(p, now) {
			count++
		}
	}
	return count
}

// peerSilencedLocked reports whether peerID currently has an active silence.
// A zero deadline is permanent; a deadline at or before now has expired. The
// caller must hold c.mu for reading or writing. Expired entries are harmless
// and can be removed by the next moderation or cleanup pass.
func peerSilencedLocked(c *Community, peerID string, now int64) bool {
	until, ok := c.silenced[peerID]
	return ok && (until == 0 || until > now)
}

// admissionErrorLocked reports why a peer is not admitted. The caller must
// hold c.mu for reading or writing and must keep that lock through the state
// change or snapshot that depends on this result.
func (s *Server) admissionErrorLocked(c *Community, peerID string, now int64) (string, int) {
	if c == nil {
		return "not a member", http.StatusForbidden
	}
	banned := c.banned[peerID]
	p, known := c.peers[peerID]
	current := known && peerPresenceCurrent(p, now)
	full := !known && activePeerCountLocked(c, now) >= s.clientLimit()
	switch {
	case banned:
		return "banned", http.StatusForbidden
	case peerSilencedLocked(c, peerID, now):
		return "peer is silenced", http.StatusForbidden
	case !known && full:
		return "community is full", http.StatusTooManyRequests
	case !current:
		return "not a member", http.StatusForbidden
	default:
		return "", 0
	}
}

// admit lets a signed key write only when it is already present and fresh, not
// banned, and the community is not past its client cap. Presence is the only
// join path. A nil community is "not a member": wall, relay, signal, and index
// must not create an empty community for a key that has never been here.
func (s *Server) admit(w http.ResponseWriter, c *Community, peerID string) bool {
	if c == nil {
		http.Error(w, "not a member", http.StatusForbidden)
		return false
	}
	c.mu.RLock()
	reason, status := s.admissionErrorLocked(c, peerID, time.Now().Unix())
	c.mu.RUnlock()
	if status != 0 {
		http.Error(w, reason, status)
		return false
	}
	return true
}

// authorizeCommunityRead authenticates a sensitive read in three layers: the
// peer signature, possession of the derived community key, and current presence.
// It never loads an unknown community into memory and never returns stored data
// after a storage error. The caller supplies the exact route payload.
func (s *Server) authorizeCommunityRead(w http.ResponseWriter, r *http.Request, cid, peerID string, ts int64, payload, peerSig, communitySig []byte, pub ed25519.PublicKey) (*Community, bool) {
	if !protocol.ValidCommunityID(cid) || !protocol.ValidPeerIDHash(peerID) {
		http.Error(w, "invalid community or peer id", http.StatusBadRequest)
		return nil, false
	}
	if !s.checkAuthAllowed(w, r, cid) {
		return nil, false
	}
	if !signedPeer(pub, cid, peerID, ts, payload, peerSig) {
		s.failAuth(w, r, cid)
		return nil, false
	}
	// A sensitive read requires an already-active community. If it is not
	// active, inspect persisted public state only into a private temporary
	// value: a rejected proof must not publish a new map entry, while unknown
	// and bad-proof responses remain indistinguishable.
	c := s.existingCommunity(cid)
	loaded := false
	if c == nil {
		var err error
		c, err = s.readCommunity(cid)
		if err != nil {
			if errors.Is(err, storage.ErrCommunityNotFound) {
				s.failAuth(w, r, cid)
			} else {
				log.Printf("community %s read load failed: %v", shortID(cid), err)
				http.Error(w, "community unavailable", http.StatusInternalServerError)
			}
			return nil, false
		}
		loaded = true
	}
	c.mu.RLock()
	communityKey := c.communityKey
	c.mu.RUnlock()
	if communityKey == "" {
		http.Error(w, "community migration required", http.StatusUpgradeRequired)
		return nil, false
	}
	communityKeyBytes, err := base64.StdEncoding.DecodeString(communityKey)
	if err != nil || len(communityKeyBytes) != ed25519.PublicKeySize {
		log.Printf("community %s has an invalid public key", shortID(cid))
		http.Error(w, "community unavailable", http.StatusInternalServerError)
		return nil, false
	}
	if !protocol.VerifyCommunity(ed25519.PublicKey(communityKeyBytes), cid, peerID, ts, payload, communitySig) {
		s.failAuth(w, r, cid)
		return nil, false
	}
	if loaded {
		// The persisted copy has no in-memory presence. Do not cache it just
		// to return a more specific error; the client must heartbeat first.
		http.Error(w, "not a member", http.StatusForbidden)
		return nil, false
	}
	if !s.admit(w, c, peerID) {
		return nil, false
	}
	s.clearFailures(clientIP(r), cid)
	return c, true
}

// samePeer reports that peerID is the SHA-256 of the signing public key.
// Verify alone accepts any id the key signs over, so a caller could name someone else.
func samePeer(pub ed25519.PublicKey, peerID string) bool {
	return protocol.PeerMatchesKey(pub, peerID)
}

// rejectSig answers 401. A short community id skips the lockout counter:
// recordFailure slices the first eight characters and would panic otherwise.
func (s *Server) rejectSig(w http.ResponseWriter, r *http.Request, cid string) {
	if len(cid) < 8 {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	s.failAuth(w, r, cid)
}

// allowWrite is the per-address budget for wall, relay, and signal posts.
// Four per second with a burst of forty-eight absorbs a client catching up.
// It is a different map from the index limiter, so one does not spend the other.
func (s *Server) allowWrite(ip string) bool {
	return s.allowNamed(&s.writeLimiter, ip, 4, 48)
}

// allowPeerWall is the per-key budget for wall posts.
// Two per second with a burst of thirty-two lets a long local wall replay, slowly.
func (s *Server) allowPeerWall(peer string) bool {
	return s.allowNamed(&s.wallPeerLimiter, peer, 2, 32)
}

// allowPeerEvents is the shared-hosting budget for one member in one community.
// One immediate read every two seconds leaves the only Python worker free
// for presence. A second read inside that gap is refused.
func (s *Server) allowPeerEvents(key string) bool {
	return s.allowNamed(&s.peerEventLimiter, key, 0.5, 1)
}

// allowNamed takes one token from a lazily created limiter map.
// The map pointer is the Server field, so each budget stays separate. A full
// map refuses new keys without replacing any existing limiter.
func (s *Server) allowNamed(slot *map[string]*rate.Limiter, key string, perSec float64, burst int) bool {
	if key == "" {
		return false
	}
	s.mu.Lock()
	lim, ok := boundedLimiter(slot, key, rate.Limit(perSec), burst)
	s.mu.Unlock()
	if !ok {
		return false
	}
	return lim.Allow()
}

// clipSignals keeps the newest signals so one sender cannot grow the inbox forever.
func clipSignals(q []SignalMsg) []SignalMsg {
	if len(q) <= signalQueueCap {
		return q
	}
	return append([]SignalMsg(nil), q[len(q)-signalQueueCap:]...)
}
