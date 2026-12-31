package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"f2f/internal/protocol"
)

// communityItemRoundTripFunc lets a test inspect a request without network I/O.
type communityItemRoundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip implements http.RoundTripper.
func (f communityItemRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

// TestCommunityItemRequestUsesExtendedTimeout checks that community-item calls
// use their dedicated client and a deadline above the short server-call wait.
func TestCommunityItemRequestUsesExtendedTimeout(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	comm := CommunityConfig{ID: strings.Repeat("a", 64), Name: "test", Secret: "test-secret"}
	previousTransport := communityItemHTTPClient.Transport
	var remaining time.Duration
	communityItemHTTPClient.Transport = communityItemRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if deadline, ok := req.Context().Deadline(); ok {
			remaining = time.Until(deadline)
		}
		return &http.Response{
			Status:     "200 OK",
			StatusCode: http.StatusOK,
			Proto:      "HTTP/1.1",
			ProtoMajor: 1,
			ProtoMinor: 1,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{}`)),
			Request:    req,
		}, nil
	})
	t.Cleanup(func() { communityItemHTTPClient.Transport = previousTransport })

	_, _, err = c.communityItemRequest(comm, "http://example.test", http.MethodGet, "/v1/community/ideas",
		protocol.CommunityItemReadPayload(protocol.CommunityItemIdea, false), nil)
	if err != nil {
		t.Fatal(err)
	}
	if remaining <= serverHTTPTimeout {
		t.Fatalf("request deadline remaining = %s, want above %s", remaining, serverHTTPTimeout)
	}
	if communityItemHTTPClient.Timeout != communityItemHTTPTimeout {
		t.Fatalf("community item client timeout = %s, want %s", communityItemHTTPClient.Timeout, communityItemHTTPTimeout)
	}
}
