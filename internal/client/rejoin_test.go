package client

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestRejoinRetriesNotAMemberOnce checks that a missing presence is repaired
// and the original request is replayed with the same body.
func TestRejoinRetriesNotAMemberOnce(t *testing.T) {
	resetRejoinForTest()
	t.Cleanup(resetRejoinForTest)

	var mu sync.Mutex
	var bodies []string
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(body))
		mu.Unlock()
		if hits.Add(1) == 1 {
			http.Error(w, "not a member", http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	var rejoins atomic.Int32
	SetRejoin(func(communityID string) error {
		if communityID != "comm-one" {
			t.Errorf("community %s", communityID)
		}
		rejoins.Add(1)
		return nil
	})

	client := &http.Client{Transport: WrapRejoinTransport(http.DefaultTransport)}
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/bot", bytes.NewReader([]byte(`{"community_id":"comm-one","peer_id":"peer-one"}`)))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if rejoins.Load() != 1 || hits.Load() != 2 {
		t.Fatalf("rejoins=%d hits=%d", rejoins.Load(), hits.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 || bodies[0] != bodies[1] {
		t.Fatalf("bodies = %#v", bodies)
	}
}

// TestRejoinLeavesBanAndPresenceAlone checks that a ban is not retried and
// that presence itself cannot start another rejoin.
func TestRejoinLeavesBanAndPresenceAlone(t *testing.T) {
	resetRejoinForTest()
	t.Cleanup(resetRejoinForTest)

	var rejoins atomic.Int32
	SetRejoin(func(string) error {
		rejoins.Add(1)
		return nil
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/presence" {
			http.Error(w, "not a member", http.StatusForbidden)
			return
		}
		http.Error(w, "banned", http.StatusForbidden)
	}))
	defer srv.Close()

	client := &http.Client{Transport: WrapRejoinTransport(http.DefaultTransport)}
	for _, path := range []string{"/v1/bot", "/v1/presence"} {
		req, err := http.NewRequest(http.MethodPost, srv.URL+path, bytes.NewReader([]byte(`{"community_id":"comm-one"}`)))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s status = %d", path, resp.StatusCode)
		}
		if path == "/v1/bot" && string(bytes.TrimSpace(body)) != "banned" {
			t.Fatalf("ban body = %q", body)
		}
	}
	if rejoins.Load() != 0 {
		t.Fatalf("rejoins = %d", rejoins.Load())
	}
}

// TestRejoinSharesOnePresence checks that concurrent membership gaps send
// a single presence before each caller retries.
func TestRejoinSharesOnePresence(t *testing.T) {
	resetRejoinForTest()
	t.Cleanup(resetRejoinForTest)

	var admitted atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !admitted.Load() {
			http.Error(w, "not a member", http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	var rejoins atomic.Int32
	SetRejoin(func(string) error {
		rejoins.Add(1)
		time.Sleep(20 * time.Millisecond)
		admitted.Store(true)
		return nil
	})

	client := &http.Client{Transport: WrapRejoinTransport(http.DefaultTransport)}
	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, err := http.NewRequest(http.MethodGet, srv.URL+"/v1/community/ideas?community_id=comm-one", nil)
			if err != nil {
				errCh <- err
				return
			}
			resp, err := client.Do(req)
			if err != nil {
				errCh <- err
				return
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusNoContent {
				errCh <- io.ErrUnexpectedEOF
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	if rejoins.Load() != 1 {
		t.Fatalf("rejoins = %d", rejoins.Load())
	}
}

// TestRejoinWithoutCallbackKeepsTheForbidden checks that library callers
// without a registered presence still see the original 403 body.
func TestRejoinWithoutCallbackKeepsTheForbidden(t *testing.T) {
	resetRejoinForTest()
	t.Cleanup(resetRejoinForTest)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not a member", http.StatusForbidden)
	}))
	defer srv.Close()

	client := &http.Client{Transport: WrapRejoinTransport(http.DefaultTransport)}
	resp, err := client.Get(srv.URL + "/v1/wall?community_id=comm-one")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || string(bytes.TrimSpace(body)) != "not a member" {
		t.Fatalf("status=%d body=%q", resp.StatusCode, body)
	}
}

// TestRejoinFailureKeepsTheForbidden checks that a refused presence leaves
// the original membership error visible and does not retry.
func TestRejoinFailureKeepsTheForbidden(t *testing.T) {
	resetRejoinForTest()
	t.Cleanup(resetRejoinForTest)

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "not a member", http.StatusForbidden)
	}))
	defer srv.Close()

	SetRejoin(func(string) error { return io.ErrClosedPipe })
	client := &http.Client{Transport: WrapRejoinTransport(http.DefaultTransport)}
	resp, err := client.Get(srv.URL + "/v1/peers?community_id=comm-one")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if hits.Load() != 1 || resp.StatusCode != http.StatusForbidden || string(bytes.TrimSpace(body)) != "not a member" {
		t.Fatalf("hits=%d status=%d body=%q", hits.Load(), resp.StatusCode, body)
	}
}
