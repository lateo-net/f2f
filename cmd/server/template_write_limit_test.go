//go:build linux

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

// TestTemplateWriteLimitPreservesExistingBuckets checks the public template
// write budget without changing the rates used by other endpoints.
func TestTemplateWriteLimitPreservesExistingBuckets(t *testing.T) {
	s := &Server{}
	for i := 0; i < templateWriteBurst; i++ {
		if !s.allowTemplateWrite("192.0.2.10") {
			t.Fatalf("request %d should use the initial burst", i)
		}
	}
	if s.allowTemplateWrite("192.0.2.10") {
		t.Fatal("a request beyond the burst was accepted")
	}
	if !s.allowTemplateWrite("192.0.2.11") {
		t.Fatal("another address lost its independent budget")
	}
}

// trackingReader records whether a handler attempted to consume its body.
type trackingReader struct {
	reads int
}

func (r *trackingReader) Read([]byte) (int, error) {
	r.reads++
	return 0, io.EOF
}

// Close satisfies http.Request.Body without hiding read attempts.
func (r *trackingReader) Close() error { return nil }

// TestTemplateWriteLimitRunsBeforeBodyRead verifies that a refused request
// does not make the handler consume an attacker-controlled body.
func TestTemplateWriteLimitRunsBeforeBodyRead(t *testing.T) {
	s := &Server{templateWriteLimiter: map[string]*rate.Limiter{
		"192.0.2.20": rate.NewLimiter(rate.Every(time.Hour), 0),
	}}
	body := &trackingReader{}
	req := httptest.NewRequest(http.MethodPost, "/v1/templates", nil)
	req.Body = body
	req.RemoteAddr = "192.0.2.20:4000"
	rec := httptest.NewRecorder()
	s.handleTemplates(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusTooManyRequests)
	}
	if body.reads != 0 {
		t.Fatalf("refused template request read its body %d time(s)", body.reads)
	}

	body = &trackingReader{}
	req = httptest.NewRequest(http.MethodPost, "/v1/image/check", nil)
	req.Body = body
	req.RemoteAddr = "192.0.2.20:4000"
	rec = httptest.NewRecorder()
	s.handleImageCheck(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("image check status = %d, want %d", rec.Code, http.StatusTooManyRequests)
	}
	if body.reads != 0 {
		t.Fatalf("refused image request read its body %d time(s)", body.reads)
	}
}
