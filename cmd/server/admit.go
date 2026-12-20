package main

import (
	"crypto/ed25519"
	"net/http"

	"f2f/internal/protocol"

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

// admit lets a signed key write only when it is already present, not banned,
// and the community is not past its client cap. Presence is the only join path.
// A nil community is "not a member": wall, relay, signal, and index must not
// create an empty community for a key that has never been here.
func (s *Server) admit(w http.ResponseWriter, c *Community, peerID string) bool {
	if c == nil {
		http.Error(w, "not a member", http.StatusForbidden)
		return false
	}
	c.mu.RLock()
	banned := c.banned[peerID]
	_, known := c.peers[peerID]
	full := len(c.peers) >= s.clientLimit()
	c.mu.RUnlock()
	if banned {
		http.Error(w, "banned", http.StatusForbidden)
		return false
	}
	if !known && full {
		http.Error(w, "community is full", http.StatusTooManyRequests)
		return false
	}
	if !known {
		http.Error(w, "not a member", http.StatusForbidden)
		return false
	}
	return true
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
// The map pointer is the Server field, so each budget stays separate.
func (s *Server) allowNamed(slot *map[string]*rate.Limiter, key string, perSec float64, burst int) bool {
	if key == "" {
		return false
	}
	s.mu.Lock()
	if *slot == nil {
		*slot = map[string]*rate.Limiter{}
	}
	lim := (*slot)[key]
	if lim == nil {
		lim = rate.NewLimiter(rate.Limit(perSec), burst)
		(*slot)[key] = lim
	}
	s.mu.Unlock()
	return lim.Allow()
}

// clipSignals keeps the newest signals so one sender cannot grow the inbox forever.
func clipSignals(q []SignalMsg) []SignalMsg {
	if len(q) <= signalQueueCap {
		return q
	}
	return append([]SignalMsg(nil), q[len(q)-signalQueueCap:]...)
}
