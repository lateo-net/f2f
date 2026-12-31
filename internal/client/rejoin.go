package client

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// notMemberBodyCap bounds the 403 body inspected before a rejoin.
	// "not a member" plus the newline from http.Error fits well below this.
	notMemberBodyCap = 64
	// rejoinShareWindow lets concurrent not-a-member replies share one presence.
	rejoinShareWindow = 2 * time.Second
)

// RejoinFunc sends a fresh presence for communityID. The client registers it
// so a missing membership can be repaired without changing server admission.
type RejoinFunc func(communityID string) error

// rejoinRoundTripper retries one community request after a 403 "not a member".
// It sits outside the community scheduler so the presence it sends can take
// the same per-community lock.
type rejoinRoundTripper struct {
	base http.RoundTripper
}

type rejoinFlight struct {
	done chan struct{}
	err  error
}

var (
	rejoinMu      sync.RWMutex
	rejoinFn      RejoinFunc
	rejoinGateMu  sync.Mutex
	rejoinFlights = map[string]*rejoinFlight{}
	rejoinOKAt    = map[string]time.Time{}
)

// SetRejoin registers the presence callback used after a 403 "not a member".
// A nil function restores the previous behavior: the 403 is returned as-is.
func SetRejoin(fn RejoinFunc) {
	rejoinMu.Lock()
	rejoinFn = fn
	rejoinMu.Unlock()
}

// currentRejoin returns the registered presence callback, if any.
func currentRejoin() RejoinFunc {
	rejoinMu.RLock()
	defer rejoinMu.RUnlock()
	return rejoinFn
}

// WrapRejoinTransport retries a community request once after rejoining.
// Presence itself is never retried this way, so a refused heartbeat cannot
// recurse. Tests that never call SetRejoin keep the unrepaired 403.
func WrapRejoinTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &rejoinRoundTripper{base: base}
}

// WrapServerTransport schedules community requests, then repairs a missing
// presence. The rejoin wrapper stays outside the scheduler lock.
func WrapServerTransport(base http.RoundTripper) http.RoundTripper {
	return WrapRejoinTransport(WrapCommunityTransport(base))
}

// rejoinHTTPClient is a short server client that can repair a missing presence.
// Long model calls use the same rejoin wrapper without the community scheduler,
// so a generation cannot hold the per-community lock.
func rejoinHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: WrapRejoinTransport(http.DefaultTransport),
	}
}

// RoundTrip sends req and, on 403 "not a member", rejoins once and retries.
func (t *rejoinRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	logMutationRequest(req)
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err != nil || resp == nil || !shouldRejoin(req, resp) {
		return resp, err
	}
	communityID, ok := rejoinCommunityID(req)
	if !ok {
		return resp, nil
	}
	if err := callRejoin(communityID); err != nil {
		return resp, nil
	}
	retry, err := replayRoundTripRequest(req)
	if err != nil {
		return resp, nil
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, notMemberBodyCap))
	resp.Body.Close()
	return base.RoundTrip(retry)
}

// shouldRejoin reports whether resp is the membership gap a fresh presence can fix.
// Ban, silence, and a blocked address stay refused.
func shouldRejoin(req *http.Request, resp *http.Response) bool {
	if currentRejoin() == nil || req == nil || req.URL == nil || resp.StatusCode != http.StatusForbidden {
		return false
	}
	if req.URL.Path == "/v1/presence" {
		return false
	}
	body, restored, err := peekResponseBody(resp, notMemberBodyCap)
	if err != nil {
		resp.Body = restored
		return false
	}
	resp.Body = restored
	return strings.TrimSpace(string(body)) == "not a member"
}

// rejoinCommunityID reads the community named by the request.
// A body that cannot be replayed is left alone and is not retried.
func rejoinCommunityID(req *http.Request) (string, bool) {
	identity, ok := communityRequestID(req)
	if !ok || identity.communityID == "" {
		return "", false
	}
	if req.Body != nil && req.GetBody == nil {
		return "", false
	}
	return identity.communityID, true
}

// peekResponseBody reads a bounded prefix and returns a body the caller can still read.
func peekResponseBody(resp *http.Response, cap int) ([]byte, io.ReadCloser, error) {
	if resp.Body == nil {
		return nil, http.NoBody, nil
	}
	prefix, err := io.ReadAll(io.LimitReader(resp.Body, int64(cap)+1))
	restored := io.NopCloser(io.MultiReader(bytes.NewReader(prefix), resp.Body))
	if err != nil {
		return prefix, &joinedBody{Reader: restored, closer: resp.Body}, err
	}
	return prefix, &joinedBody{Reader: restored, closer: resp.Body}, nil
}

// joinedBody closes the original response body after the restored reader is done.
type joinedBody struct {
	io.Reader
	closer io.Closer
}

// Close releases the original response body.
func (b *joinedBody) Close() error {
	if b.closer == nil {
		return nil
	}
	return b.closer.Close()
}

// replayRoundTripRequest clones req with a fresh body for the single retry.
func replayRoundTripRequest(req *http.Request) (*http.Request, error) {
	retry := req.Clone(req.Context())
	if req.Body == nil {
		return retry, nil
	}
	if req.GetBody == nil {
		return nil, io.ErrUnexpectedEOF
	}
	body, err := req.GetBody()
	if err != nil {
		return nil, err
	}
	retry.Body = body
	return retry, nil
}

// callRejoin sends one presence per community, sharing an in-flight call
// and a short success window so a burst of 403 replies cannot stampede.
func callRejoin(communityID string) error {
	fn := currentRejoin()
	if fn == nil {
		return io.ErrClosedPipe
	}
	rejoinGateMu.Lock()
	if at, ok := rejoinOKAt[communityID]; ok && time.Since(at) < rejoinShareWindow {
		rejoinGateMu.Unlock()
		return nil
	}
	if flight := rejoinFlights[communityID]; flight != nil {
		rejoinGateMu.Unlock()
		<-flight.done
		return flight.err
	}
	flight := &rejoinFlight{done: make(chan struct{})}
	rejoinFlights[communityID] = flight
	rejoinGateMu.Unlock()

	err := fn(communityID)

	rejoinGateMu.Lock()
	flight.err = err
	delete(rejoinFlights, communityID)
	if err == nil {
		rejoinOKAt[communityID] = time.Now()
	}
	close(flight.done)
	rejoinGateMu.Unlock()
	return err
}

// resetRejoinForTest clears the callback and the coalesce window.
func resetRejoinForTest() {
	SetRejoin(nil)
	rejoinGateMu.Lock()
	rejoinFlights = map[string]*rejoinFlight{}
	rejoinOKAt = map[string]time.Time{}
	rejoinGateMu.Unlock()
}
