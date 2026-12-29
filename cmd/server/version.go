//go:build linux

package main

import (
	"log"
	"time"
)

// logRejected writes one refused presence, including the version the client claimed.
// The same peer, reason, and version are logged at most once a minute so a
// heartbeat from a banned client does not fill the file. The server version
// is not included: this path did not accept the client.
func (s *Server) logRejected(peer, cid, claimed, reason string) {
	key := peer + "|" + cid + "|" + reason + "|" + claimed
	now := time.Now()
	s.mu.Lock()
	prev, exists := s.verSeen[key]
	if exists && now.Sub(prev) < time.Minute {
		s.mu.Unlock()
		return
	}
	if !exists {
		if s.verSeen == nil {
			s.verSeen = map[string]time.Time{}
		}
		cut := now.Add(-time.Minute)
		for k, t := range s.verSeen {
			if !t.After(cut) {
				delete(s.verSeen, k)
			}
		}
		// A full live cache refuses a new log key. Never clear the map to make
		// room, since that would let an attacker reset log-suppression state.
		if len(s.verSeen) >= maxVerSeenEntries {
			s.mu.Unlock()
			return
		}
	}
	s.verSeen[key] = now
	s.mu.Unlock()
	log.Printf("peer %s rejected %s: %s version %s", shortID(peer), shortID(cid), reason, claimed)
}
