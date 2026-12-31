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

// TestMutationLogHidesRoutineHookPoll checks that a moderator pull stays out of
// the normal change log, returns with debug, and that a real hook change stays visible.
func TestMutationLogHidesRoutineHookPoll(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() {
		log.SetOutput(previous)
		SetMutationDebug(false)
	})
	SetMutationDebug(false)

	body := `{"community_id":"aaaaaaaaaaaaaaaa","peer_id":"bbbbbbbbbbbbbbbb","payload":"hook|pull","signature":"do-not-log"}`
	pull, err := http.NewRequest(http.MethodPost, "http://server/v1/community/hook", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	logMutationRequest(pull)
	if logs.Len() != 0 {
		t.Fatalf("routine hook pull should stay out of the normal log: %s", logs.String())
	}

	logs.Reset()
	enable, err := http.NewRequest(http.MethodPost, "http://server/v1/community/hook", strings.NewReader(`{"community_id":"aaaaaaaaaaaaaaaa","peer_id":"bbbbbbbbbbbbbbbb","payload":"hook|enable","signature":"do-not-log"}`))
	if err != nil {
		t.Fatal(err)
	}
	logMutationRequest(enable)
	out := logs.String()
	if !strings.Contains(out, "client change POST /v1/community/hook") || strings.Contains(out, "do-not-log") || strings.Contains(out, "hook|enable") {
		t.Fatalf("hook enable should stay a safe change trace: %s", out)
	}

	logs.Reset()
	SetMutationDebug(true)
	logMutationRequest(pull)
	out = logs.String()
	if !strings.Contains(out, "client change POST /v1/community/hook") ||
		!strings.Contains(out, "community=aaaaaaaa") || !strings.Contains(out, "peer=bbbbbbbb") {
		t.Fatalf("debug hook pull was not logged: %s", out)
	}
	if strings.Contains(out, "do-not-log") || strings.Contains(out, "hook|pull") {
		t.Fatalf("debug hook log exposed the payload: %s", out)
	}
}
