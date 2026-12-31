package client

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestMutationLogRecordsChangeWithoutPayload checks the client-side trace and
// the redaction of identifiers, bodies, and hook credentials.
func TestMutationLogRecordsChangeWithoutPayload(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })

	communityID := strings.Repeat("a", 64)
	peerID := strings.Repeat("b", 64)
	body := []byte(`{"community_id":"` + communityID + `","peer_id":"` + peerID + `","secret":"do-not-log","signature":"do-not-log"}`)
	req, err := http.NewRequest(http.MethodPost, "http://server/v1/community/poll", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	logMutationRequest(req)
	out := logs.String()
	if !strings.Contains(out, "client change POST /v1/community/poll") ||
		!strings.Contains(out, "community=aaaaaaaa") || !strings.Contains(out, "peer=bbbbbbbb") {
		t.Fatalf("missing safe change trace: %s", out)
	}
	for _, forbidden := range []string{"do-not-log", communityID, peerID, "signature"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("log exposed %q: %s", forbidden, out)
		}
	}

	logs.Reset()
	presence := httptest.NewRequest(http.MethodPost, "/v1/presence", nil)
	logMutationRequest(presence)
	if logs.Len() != 0 {
		t.Fatalf("presence heartbeat should not be logged as a change: %s", logs.String())
	}
	if got := mutationShortID("bad\nid"); got != "bad_id" {
		t.Fatalf("identifier was not sanitized: %q", got)
	}

	logs.Reset()
	bot := httptest.NewRequest(http.MethodPost, "/v1/bot", nil)
	logMutationRequest(bot)
	if logs.Len() != 0 {
		t.Fatalf("routine bot traffic should not be logged as a change: %s", logs.String())
	}

	logs.Reset()
	clear, err := http.NewRequest(http.MethodPost, "http://server/v1/bot", strings.NewReader(`{"message":"/clear","community_id":"cccccccc","peer_id":"dddddddd"}`))
	if err != nil {
		t.Fatal(err)
	}
	logMutationRequest(clear)
	if !strings.Contains(logs.String(), "client change POST /v1/bot") {
		t.Fatalf("state-changing bot command was not logged: %s", logs.String())
	}

	logs.Reset()
	hook := httptest.NewRequest(http.MethodPost, "/v1/hook/secret-token", nil)
	logMutationRequest(hook)
	if !strings.Contains(logs.String(), "/v1/hook/:token") || strings.Contains(logs.String(), "secret-token") {
		t.Fatalf("hook route was not redacted: %s", logs.String())
	}
}
