//go:build linux

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/time/rate"
)

// TestPostLimitCoversUnknownRoutesAndMalformedBodies checks that the public
// POST budget runs before routing and before JSON decoding.
func TestPostLimitCoversUnknownRoutesAndMalformedBodies(t *testing.T) {
	s := &Server{postLimiter: map[string]*rate.Limiter{
		"192.0.2.10": rate.NewLimiter(rate.Limit(0), 1),
	}}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := s.limitPosts(next)

	first := httptest.NewRequest(http.MethodPost, "/v1/not-a-route", nil)
	first.RemoteAddr = "192.0.2.10:1234"
	firstRec := httptest.NewRecorder()
	handler.ServeHTTP(firstRec, first)
	if firstRec.Code != http.StatusNoContent {
		t.Fatalf("first POST status = %d, want next handler", firstRec.Code)
	}

	for _, tc := range []struct {
		path string
		body string
	}{{"/v1/not-a-route", ""}, {"/v1/community/poll", "{"}} {
		req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
		req.RemoteAddr = "192.0.2.10:1234"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("POST %s status = %d, want 429", tc.path, rec.Code)
		}
	}

	get := httptest.NewRequest(http.MethodGet, "/v1/not-a-route", nil)
	get.RemoteAddr = "192.0.2.10:1234"
	getRec := httptest.NewRecorder()
	handler.ServeHTTP(getRec, get)
	if getRec.Code != http.StatusNoContent {
		t.Fatalf("GET should bypass POST budget, status = %d", getRec.Code)
	}
}
