//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"f2f/internal/bot"
	"f2f/internal/protocol"
)

// signedSensitiveReadQuery builds one signed GET query. An empty proofPayload
// omits community_signature; a different value tests payload binding.
func signedSensitiveReadQuery(cid string, id *protocol.PeerIdentity, payload, proofPayload string) url.Values {
	ts := time.Now().Unix()
	sig := id.Sign(cid, id.ID, ts, []byte(payload))
	q := url.Values{}
	q.Set("community_id", cid)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(ts, 10))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	if proofPayload != "" {
		q.Set("community_signature", testCommunityProof(cid, id, ts, proofPayload))
	}
	return q
}

// TestSignalPollRequiresCommunityProof checks that a peer signature alone
// cannot drain a community's signal queue.
func TestSignalPollRequiresCommunityProof(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, id)
	c := s.existingCommunity(cid)
	if c == nil {
		t.Fatal("presence did not load the community")
	}
	c.mu.Lock()
	c.signals[id.ID] = []SignalMsg{{From: "peer", Payload: "secret", TS: time.Now().Unix()}}
	c.mu.Unlock()

	missing := signedSensitiveReadQuery(cid, id, "signal-poll", "")
	rec := httptest.NewRecorder()
	s.handleSignal(rec, httptest.NewRequest(http.MethodGet, "/v1/signal?"+missing.Encode(), nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing proof: %d %s", rec.Code, rec.Body.String())
	}
	c.mu.RLock()
	queued := len(c.signals[id.ID])
	c.mu.RUnlock()
	if queued != 1 {
		t.Fatal("rejected poll drained the signal queue")
	}

	wrong := signedSensitiveReadQuery(cid, id, "signal-poll", "other")
	rec = httptest.NewRecorder()
	s.handleSignal(rec, httptest.NewRequest(http.MethodGet, "/v1/signal?"+wrong.Encode(), nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong proof payload: %d %s", rec.Code, rec.Body.String())
	}

	valid := signedSensitiveReadQuery(cid, id, "signal-poll", "signal-poll")
	rec = httptest.NewRecorder()
	s.handleSignal(rec, httptest.NewRequest(http.MethodGet, "/v1/signal?"+valid.Encode(), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("valid poll: %d %s", rec.Code, rec.Body.String())
	}
	c.mu.RLock()
	queued = len(c.signals[id.ID])
	c.mu.RUnlock()
	if queued != 0 {
		t.Fatal("valid poll did not drain the signal queue")
	}
}

// TestIndexReadRequiresCommunityProof checks the same proof boundary for the
// encrypted index listing.
func TestIndexReadRequiresCommunityProof(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, id)

	for _, test := range []struct {
		name         string
		proofPayload string
		want         int
	}{
		{name: "missing", proofPayload: "", want: http.StatusUnauthorized},
		{name: "wrong payload", proofPayload: "wall-read", want: http.StatusUnauthorized},
		{name: "valid", proofPayload: "GET /v1/index", want: http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			q := signedSensitiveReadQuery(cid, id, "GET /v1/index", test.proofPayload)
			rec := httptest.NewRecorder()
			s.handleIndex(rec, httptest.NewRequest(http.MethodGet, "/v1/index?"+q.Encode(), nil))
			if rec.Code != test.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, test.want, rec.Body.String())
			}
		})
	}
}

// TestCommunityModReadRequiresCommunityProof covers the moderator policy and
// requires current admission as well as both signatures. A policy read must not
// disclose the prompt to an absent peer or to a proof for another route.
func TestCommunityModReadRequiresCommunityProof(t *testing.T) {
	s, cid := wallChainFixture(t)
	mod, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.SetCreator(cid, mod.ID); err != nil {
		t.Fatal(err)
	}

	absent := signedSensitiveReadQuery(cid, mod, "mod-read", "mod-read")
	rec := httptest.NewRecorder()
	s.handleSetCommunityMod(rec, httptest.NewRequest(http.MethodGet, "/v1/community/mod?"+absent.Encode(), nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("absent peer: %d %s", rec.Code, rec.Body.String())
	}

	announcePresence(t, s, cid, mod)
	for _, test := range []struct {
		name         string
		proofPayload string
		want         int
	}{
		{name: "missing", proofPayload: "", want: http.StatusUnauthorized},
		{name: "wrong payload", proofPayload: "wall-read", want: http.StatusUnauthorized},
		{name: "valid", proofPayload: "mod-read", want: http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			q := signedSensitiveReadQuery(cid, mod, "mod-read", test.proofPayload)
			rec := httptest.NewRecorder()
			s.handleSetCommunityMod(rec, httptest.NewRequest(http.MethodGet, "/v1/community/mod?"+q.Encode(), nil))
			if rec.Code != test.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, test.want, rec.Body.String())
			}
		})
	}
}

// TestBotAdmissionRechecksSensitiveReadAndResponse simulates revocation after
// the route's first admission check. Neither a sensitive read nor its final
// response may continue after the peer's presence expires.
func TestBotAdmissionRechecksSensitiveReadAndResponse(t *testing.T) {
	for _, test := range []struct {
		name       string
		allowCalls int
	}{
		{name: "before sensitive read", allowCalls: 1},
		{name: "before final response", allowCalls: 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, cid := wallChainFixture(t)
			id, err := protocol.NewPeerIdentity()
			if err != nil {
				t.Fatal(err)
			}
			announcePresence(t, s, cid, id)
			c := s.existingCommunity(cid)
			c.mu.Lock()
			c.peers[id.ID].LastSeen = time.Now().Unix() - presenceTTL - 1
			c.mu.Unlock()

			calls := 0
			check := func() error {
				calls++
				if calls <= test.allowCalls {
					return nil
				}
				return s.botAdmissionChecker(cid, id.ID)()
			}
			reply, err := s.handleBotMessageProfileStreamWithAdmission(context.Background(), cid, id.ID, "/peers", "", "default", nil, check)
			if err == nil || reply != "" {
				t.Fatalf("revoked reply = %q, err = %v", reply, err)
			}
			var admissionErr *botAdmissionError
			if !errors.As(err, &admissionErr) {
				t.Fatalf("error type = %T, want admission error", err)
			}
		})
	}
}

// TestBotNonStreamingGenerationUsesRequestContext checks that cancelling the
// HTTP request interrupts a non-streaming assistant generation.
func TestBotNonStreamingGenerationUsesRequestContext(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, id)
	s.botSlots = make(chan struct{}, 2)

	started := make(chan struct{}, 1)
	release := make(chan struct{})
	modelServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ps":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]any{{"name": "m", "context_length": 65536}}})
		case "/api/generate":
			started <- struct{}{}
			<-release
		default:
			http.NotFound(w, r)
		}
	}))
	defer modelServer.Close()
	s.ollama = bot.New(modelServer.URL, "m")

	const message = "hello"
	ts := time.Now().Unix()
	body, _ := json.Marshal(map[string]any{
		"community_id": cid,
		"peer_id":      id.ID,
		"message":      message,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(id.Sign(cid, id.ID, ts, []byte(message))),
		"public_key":   base64.StdEncoding.EncodeToString(id.PublicKey),
	})
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/v1/bot", bytes.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		s.handleBot(rec, req)
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("generation did not start")
	}
	cancel()
	timedOut := false
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		timedOut = true
	}
	// Release the mock even when cancellation is broken, so a failing test
	// cannot leave httptest.Server.Close blocked forever.
	close(release)
	if timedOut {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
		t.Fatal("cancelled generation did not return")
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("reply")) || bytes.Contains(rec.Body.Bytes(), []byte("chunk")) {
		t.Fatalf("cancelled request returned generated data: %s", rec.Body.String())
	}
}
