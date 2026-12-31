package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	f2fclient "f2f/internal/client"
)

// TestMaybeUpgradeCommunitySecretLogsAutomaticUpdate checks that a connected
// client stores a fetched secret transparently and logs only safe metadata.
func TestMaybeUpgradeCommunitySecretLogsAutomaticUpdate(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.indexPaused.Store(true)

	cid := strings.Repeat("a", 64)
	oldSecret := "old-secret-with-letters-123"
	newSecret := "new-secret-with-letters-456"
	comm := CommunityConfig{ID: cid, Name: "test", Secret: oldSecret, SecretGeneration: 1}
	c.config.Communities = []CommunityConfig{comm}

	blob, err := encryptRekeyBlob(oldSecret, newSecret, 2)
	if err != nil {
		t.Fatal(err)
	}
	encodedBlob := base64.StdEncoding.EncodeToString(blob)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/community/rekey":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"generation": 2, "rekey_blob": encodedBlob})
		case "/v1/presence":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c.config.ServerURL = server.URL

	var logs bytes.Buffer
	previousLog := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previousLog) })

	updated := c.maybeUpgradeCommunitySecret(comm, server.URL, f2fclient.PresenceReply{SecretGen: 2, SecretGenSet: true})
	if updated.Secret != newSecret || updated.PreviousSecret != oldSecret || updated.SecretGeneration != 2 {
		t.Fatalf("automatic update returned %+v", updated)
	}
	out := logs.String()
	if !strings.Contains(out, "secret updated automatically from_generation=1 to_generation=2") {
		t.Fatalf("missing automatic update trace: %s", out)
	}
	for _, forbidden := range []string{oldSecret, newSecret, encodedBlob} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("log exposed secret material %q: %s", forbidden, out)
		}
	}
}
