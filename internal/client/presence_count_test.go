package client

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"f2f/internal/protocol"
)

func TestSendPresenceReadsCommunityItemCounts(t *testing.T) {
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(protocol.PollsCountHeader, "3")
		w.Header().Set(protocol.IdeasCountHeader, "2")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	reply, err := SendPresence(server.URL, strings.Repeat("a", 64), "127.0.0.1:1025", "", "", id, "a-test-community-secret")
	if err != nil {
		t.Fatal(err)
	}
	if !reply.PollsCountSet || reply.PollsCount != 3 || !reply.IdeasCountSet || reply.IdeasCount != 2 {
		t.Fatalf("presence counts = %+v", reply)
	}
}
