package client

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	communityRequestGap = 2 * time.Second
	communityRepeatGap  = 8 * time.Second
	communitySeenTTL    = 30 * time.Second
	communityBodyCap    = 64 << 10
)

// communityRequestScheduler reserves staggered start times for community-
// scoped requests once a second community appears in the same peer/server
// scope. A separate lock per community prevents a burst from one community
// while other communities keep their own schedule.
type communityRequestScheduler struct {
	mu         sync.Mutex
	next       map[string]time.Time
	last       map[string]time.Time
	locks      map[string]*sync.Mutex
	seen       map[string]map[string]time.Time
	requestGap time.Duration
	repeatGap  time.Duration
}

// newCommunityRequestScheduler creates a scheduler with explicit gaps, which
// also makes the scheduling logic testable without real waits.
func newCommunityRequestScheduler(requestGap, repeatGap time.Duration) *communityRequestScheduler {
	return &communityRequestScheduler{
		next:       make(map[string]time.Time),
		last:       make(map[string]time.Time),
		locks:      make(map[string]*sync.Mutex),
		seen:       make(map[string]map[string]time.Time),
		requestGap: requestGap,
		repeatGap:  repeatGap,
	}
}

// communityRequestIdentity identifies the peer and community carried by a
// request. The peer scope keeps different clients and tests isolated.
type communityRequestIdentity struct {
	peerID      string
	communityID string
}

// lockFor returns the serialization lock for one peer/community pair.
func (s *communityRequestScheduler) lockFor(scope, communityID string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locks == nil {
		s.locks = make(map[string]*sync.Mutex)
	}
	key := scope + "\x00" + communityID
	lock := s.locks[key]
	if lock == nil {
		lock = &sync.Mutex{}
		s.locks[key] = lock
	}
	return lock
}

// schedule reserves the next start time for a community in one peer/server
// scope. Single-community scopes are never delayed; a second community enables
// staggering, and old community IDs expire so leaving a community disables it.
func (s *communityRequestScheduler) schedule(scope, communityID string) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.next == nil {
		s.next = make(map[string]time.Time)
	}
	if s.last == nil {
		s.last = make(map[string]time.Time)
	}
	if s.seen == nil {
		s.seen = make(map[string]map[string]time.Time)
	}
	now := time.Now()
	seen := s.seen[scope]
	if seen == nil {
		seen = make(map[string]time.Time)
		s.seen[scope] = seen
	}
	seen[communityID] = now
	for id, at := range seen {
		if now.Sub(at) > communitySeenTTL {
			delete(seen, id)
		}
	}
	key := scope + "\x00" + communityID
	if len(seen) < 2 {
		// A single-community client keeps its ordinary immediate behavior.
		// Remember the request so the first request of a second community is
		// separated from it when multi-community scheduling begins.
		s.next[scope] = now.Add(s.requestGap)
		s.last[key] = now
		return 0
	}
	start := now
	if next := s.next[scope]; next.After(start) {
		start = next
	}
	if previous := s.last[key]; !previous.IsZero() && start.Sub(previous) < s.repeatGap {
		candidate := previous.Add(s.repeatGap)
		if candidate.After(start) {
			start = candidate
		}
	}
	s.next[scope] = start.Add(s.requestGap)
	s.last[key] = start
	return time.Until(start)
}

// communityRoundTripper applies the scheduler only to community-scoped
// heartbeat and refresh endpoints. Peer lists and /v1/info bypass it.
type communityRoundTripper struct {
	base      http.RoundTripper
	scheduler *communityRequestScheduler
}

// RoundTrip schedules a community request before delegating it to base.
func (t *communityRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	// Interactive mutations and community-item refreshes must not wait behind
	// the presence scheduler: delaying them makes forms and the UI appear stuck.
	if req.Method != http.MethodGet || communityItemRequestPath(req.URL.Path) {
		return base.RoundTrip(req)
	}
	identity, ok := communityRequestID(req)
	if !ok || !communityRequestPath(req.URL.Path) {
		return base.RoundTrip(req)
	}
	scope := req.URL.Host
	if identity.peerID != "" {
		scope += "\x00" + identity.peerID
	}
	scheduler := t.scheduler
	if scheduler == nil {
		scheduler = defaultCommunityScheduler
	}
	lock := scheduler.lockFor(scope, identity.communityID)
	lock.Lock()
	defer lock.Unlock()
	if wait := scheduler.schedule(scope, identity.communityID); wait > 0 {
		time.Sleep(wait)
	}
	return base.RoundTrip(req)
}

// WrapCommunityTransport wraps base with the process-wide community scheduler.
// The scheduler is shared by the client and internal API HTTP clients, but its
// state is scoped by server and peer identity.
func WrapCommunityTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &communityRoundTripper{base: base, scheduler: defaultCommunityScheduler}
}

var defaultCommunityScheduler = newCommunityRequestScheduler(communityRequestGap, communityRepeatGap)

// communityItemRequestPath reports interactive poll, idea, and wall routes.
// These requests are driven by form submissions and immediate UI refreshes, so
// they must bypass the background community scheduler.
func communityItemRequestPath(path string) bool {
	if path == "/v1/wall" || path == "/v1/wall/bot-report" {
		return true
	}
	for _, prefix := range []string{
		"/v1/community/poll",
		"/v1/community/idea",
		"/v1/community/polls",
		"/v1/community/ideas",
	} {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

// communityRequestPath limits scheduling to heartbeat and community refresh
// endpoints. In particular, peer lists and /v1/info are not touched.
func communityRequestPath(path string) bool {
	switch path {
	case "/v1/presence", "/v1/role", "/v1/mod", "/v1/bot":
		return true
	}
	return strings.HasPrefix(path, "/v1/community/")
}

// communityRequestID extracts peer_id and community_id from a query or a
// replayable JSON body. A body that cannot be replayed is left untouched and
// is not scheduled.
func communityRequestID(req *http.Request) (communityRequestIdentity, bool) {
	if req == nil || req.URL == nil {
		return communityRequestIdentity{}, false
	}
	identity := communityRequestIdentity{
		peerID:      req.URL.Query().Get("peer_id"),
		communityID: req.URL.Query().Get("community_id"),
	}
	if identity.communityID != "" {
		return identity, true
	}
	if req.GetBody == nil {
		return communityRequestIdentity{}, false
	}
	body, err := req.GetBody()
	if err != nil {
		return communityRequestIdentity{}, false
	}
	defer body.Close()
	var payload struct {
		PeerID      string `json:"peer_id"`
		CommunityID string `json:"community_id"`
	}
	if json.NewDecoder(io.LimitReader(body, communityBodyCap)).Decode(&payload) != nil {
		return communityRequestIdentity{}, false
	}
	identity.peerID = payload.PeerID
	identity.communityID = payload.CommunityID
	return identity, identity.communityID != ""
}
