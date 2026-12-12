package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"f2f/internal/protocol"
)

// TestHookActionPull checks the signed payload and the notices returned to the moderator.
func TestHookActionPull(t *testing.T) {
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/community/hook" {
			t.Errorf("path %s", r.URL.Path)
		}
		var req struct {
			Payload string `json:"payload"`
			PeerID  string `json:"peer_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req.Payload != "hook|pull" || req.PeerID != id.ID {
			t.Errorf("payload %q peer %s", req.Payload, req.PeerID)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"enabled":true,"events":["build"]}`))
	}))
	defer srv.Close()
	got, err := HookAction(srv.URL, "cid", "pull", id)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || len(got.Events) != 1 || got.Events[0] != "build" {
		t.Fatalf("%+v", got)
	}
	if _, err := HookAction(srv.URL, "cid", "nope", id); err == nil {
		t.Fatal("unknown action should fail before the request")
	}
}
