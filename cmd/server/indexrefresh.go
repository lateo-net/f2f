//go:build linux

package main

import (
	"hash/fnv"
	"time"
)

// indexRefreshLead is how long before expiry an online client is asked to
// send its index again. One successful upload then moves the deadline by
// the whole configured lifetime, not by this margin.
const indexRefreshLead = 8 * time.Hour

// indexMissingGrace is the quiet period after the server first notices a
// present client with no index. Building that index can take a long time on
// a first share, so the first ask waits X hours.
const indexMissingGrace = 2 * time.Hour

// indexMissingEvery is how often a client who is still present, and still
// has no index, is asked again. Heartbeats are much faster. A large index
// must not be pulled on each of them.
const indexMissingEvery = 8 * time.Hour

// indexAskWindow is how long presence replies repeat one missing-index ask.
// Heartbeats during these 32 minutes carry the same ask. The client
// answers it once, then waits indexMissingEvery.
const indexAskWindow = 32 * time.Minute

// indexAsk remembers the next missing-index solicitation for one member.
// until keeps the header on the replies that follow the moment it fires.
type indexAsk struct {
	next  int64
	until int64
}

// indexRefreshLeadSec is the ask margin for a lifetime of ttlSec seconds.
// A configured lifetime shorter than the usual margin uses a quarter of
// itself, so a short TTL does not ask on every presence.
func indexRefreshLeadSec(ttlSec int64) int64 {
	if ttlSec <= 0 {
		ttlSec = int64(defaultIndexTTLHours) * 3600
	}
	lead := int64(indexRefreshLead / time.Second)
	if lead >= ttlSec {
		lead = ttlSec / 4
		if lead < 1 {
			lead = 1
		}
	}
	return lead
}

// indexRefreshDue reports whether this presence should carry the refresh
// header, and the ask state to store afterwards.
// has is false when this server has no index for the member. That case is
// paced by ask. An index that is only growing old is asked on each presence
// until a new upload moves its receipt time. The client spaces those uploads.
func indexRefreshDue(now, received int64, has bool, ask indexAsk, ttlSec, spread int64) (bool, indexAsk) {
	if has {
		if ttlSec <= 0 {
			ttlSec = int64(defaultIndexTTLHours) * 3600
		}
		lead := indexRefreshLeadSec(ttlSec)
		if now-received >= ttlSec-lead {
			return true, ask
		}
		return false, ask
	}
	if ask.until > now {
		return true, ask
	}
	if ask.next > now {
		return false, ask
	}
	if ask.next == 0 {
		if spread < 0 {
			spread = 0
		}
		ask.next = now + int64(indexMissingGrace/time.Second) + spread
		return false, ask
	}
	ask.until = now + int64(indexAskWindow/time.Second)
	ask.next = now + int64(indexMissingEvery/time.Second)
	return true, ask
}

// indexReceivedAt returns the receipt time of this member's index.
// The second result is false when this server has no copy. A database error
// is reported as a fresh index, so a lock timeout does not ask every present
// client to upload.
func (s *Server) indexReceivedAt(c *Community, cid, peer string) (int64, bool) {
	if s.persistIndexes && s.store != nil {
		ts, err := s.store.FileIndexUpdatedAt(cid, peer)
		if err != nil {
			return time.Now().Unix(), true
		}
		return ts, ts > 0
	}
	if c == nil {
		return 0, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	ts, ok := c.indexTS[peer]
	if !ok || len(c.indexes[peer]) == 0 {
		return 0, false
	}
	return ts, true
}

// indexAskSpread is a stable delay of less than one hour for this peer.
// After a restart, missing-index asks would otherwise all fall in the same
// window. The volume stays the same. The spike does not.
func indexAskSpread(peer string) int64 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(peer))
	return int64(h.Sum32() % 3600)
}

// indexAsksQuiet reports whether index solicitations must stop.
// A high or full RAM budget would refuse the blob, so asking only makes
// clients upload into a refusal. Disk-backed indexes are not in that budget.
func indexAsksQuiet(persist bool, level string) bool {
	return !persist && (level == "high" || level == "full")
}

// indexAskAfterLeave is the ask state after this peer drops out of presence.
// A peer who left before the ask window ended is asked once on return.
// A schedule that is still in the future is kept. An empty state is dropped.
func indexAskAfterLeave(ask indexAsk, lastSeen int64) (indexAsk, bool) {
	if ask.until > 0 && lastSeen < ask.until {
		return indexAsk{next: 1}, true
	}
	if ask.next == 0 && ask.until == 0 {
		return indexAsk{}, false
	}
	return ask, true
}

// indexRefreshValue is the presence header value for this member, and whether
// the server still holds a copy it is not asking to replace.
// An empty refresh means this presence is not asking. "1" is an index nearing
// expiry. "2" is a present client who still has no index. The header is
// advisory: POST /v1/index keeps its own rate limit. While the RAM budget is
// high, neither value is sent, and a held copy stays advertised so a restart
// does not upload a blob the server would refuse.
func (s *Server) indexRefreshValue(c *Community, cid, peer string) (refresh string, held bool) {
	if cid == "" || peer == "" {
		return "", false
	}
	received, has := s.indexReceivedAt(c, cid, peer)
	level, _, _, _ := s.indexUse()
	quiet := indexAsksQuiet(s.persistIndexes, level)
	key := cid + "|" + peer
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.indexAsk == nil {
		s.indexAsk = map[string]indexAsk{}
	}
	prev := s.indexAsk[key]
	due, next := indexRefreshDue(time.Now().Unix(), received, has, prev, int64(s.indexTTLHours)*3600, indexAskSpread(peer))
	if quiet && due {
		return "", has
	}
	s.indexAsk[key] = next
	if !due {
		return "", has
	}
	if has {
		return "1", false
	}
	return "2", false
}
