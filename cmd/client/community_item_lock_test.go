package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"f2f/internal/protocol"
)

// TestCommunityItemRefreshDoesNotHoldEditLock checks that a slow read after a
// successful create does not prevent another signed mutation from being sent.
func TestCommunityItemRefreshDoesNotHoldEditLock(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	cid := strings.Repeat("a", 64)
	comm := CommunityConfig{ID: cid, Name: "test", Secret: "test-secret"}
	c.config.Communities = []CommunityConfig{comm}
	c.configGeneration = 1

	refreshStarted := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	pollPosted := make(chan struct{}, 1)
	pollRefreshStarted := make(chan struct{}, 1)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/community/idea":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/community/poll":
			pollPosted <- struct{}{}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/community/ideas":
			select {
			case refreshStarted <- struct{}{}:
			default:
			}
			<-release
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "count": 0})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/community/polls":
			select {
			case pollRefreshStarted <- struct{}{}:
			default:
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "count": 0})
		case r.Method == http.MethodGet && (r.URL.Path == "/v1/community/polls/votes" || r.URL.Path == "/v1/community/ideas/reactions"):
			_ = json.NewEncoder(w).Encode(map[string]any{"responses": []any{}, "count": 0})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	defer unblock()
	c.config.ServerURL = server.URL

	firstErr := make(chan error, 1)
	go func() {
		firstErr <- c.createCommunityItem(comm, server.URL, 1, protocol.CommunityItemIdea, "idea", "", nil, false)
	}()
	select {
	case <-refreshStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("first create did not reach its refresh")
	}

	secondErr := make(chan error, 1)
	go func() {
		secondErr <- c.createCommunityItem(comm, server.URL, 1, protocol.CommunityItemPoll, "poll", "", []string{"one", "two"}, false)
	}()
	select {
	case <-pollPosted:
	case <-time.After(5 * time.Second):
		t.Fatal("second create was blocked by the first refresh")
	}
	select {
	case <-pollRefreshStarted:
		t.Fatal("second refresh started before the first refresh completed")
	default:
	}
	unblock()

	for name, result := range map[string]<-chan error{"first": firstErr, "second": secondErr} {
		select {
		case err := <-result:
			if err != nil {
				t.Fatalf("%s create failed: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s create did not finish", name)
		}
	}
}
