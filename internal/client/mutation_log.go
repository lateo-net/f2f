package client

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"sync/atomic"
)

// mutationDebug is set once at client startup. Routine hook polls stay out of
// the normal log and reappear only when this flag is on.
var mutationDebug atomic.Bool

// SetMutationDebug records whether the client was started with -debug.
// The moderator hook poll is a read repeated on the wall cadence; its change
// line is useful only while diagnosing that poll.
func SetMutationDebug(on bool) {
	mutationDebug.Store(on)
}

// mutationLogSkipped reports POST routes that only probe, query, or relay
// routine traffic. They are deliberately excluded so heartbeats, model calls,
// and peer message relays do not fill the change log.
func mutationLogSkipped(path string) bool {
	switch path {
	case "/v1/presence", "/v1/bot", "/v1/relay", "/v1/signal",
		"/v1/moderate-text", "/v1/community/challenge", "/v1/image/check":
		return true
	}
	return false
}

// mutationLogPath returns a query-free, control-character-free route for logs.
// Hook tokens are replaced because they are credentials, not route metadata.
func mutationLogPath(path string) string {
	if strings.HasPrefix(path, "/v1/hook/") {
		return "/v1/hook/:token"
	}
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '/' || r == '_' || r == '-' || r == '.' {
			return r
		}
		return '_'
	}, path)
}

// mutationShortID keeps identifiers useful in logs without exporting a full
// peer or community identifier.
func mutationShortID(id string) string {
	id = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			return r
		}
		return '_'
	}, id)
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// botMutationRequest recognizes chatbot commands that change state. It reads
// only the replayable message field and never includes that message in a log.
func botMutationRequest(req *http.Request) bool {
	if req.GetBody == nil {
		return false
	}
	body, err := req.GetBody()
	if err != nil {
		return false
	}
	defer body.Close()
	var payload struct {
		Message string `json:"message"`
	}
	if json.NewDecoder(io.LimitReader(body, 16<<10)).Decode(&payload) != nil {
		return false
	}
	message := strings.ToLower(strings.TrimSpace(payload.Message))
	if message == "/clear" {
		return true
	}
	for _, prefix := range []string{
		"/mute ", "/unmute ", "/silence ", "/kick ", "/ban ", "/unban ", "/abdicate ", "/claim ",
	} {
		if strings.HasPrefix(message, prefix) {
			return true
		}
	}
	return false
}

// hookRoutineRequest reports a moderator hook read: pull or status.
// Those calls repeat while the client moderates a community, and the change
// line cannot say whether a notice was returned. An unreadable body is treated
// as routine so a poll cannot refill the normal log.
func hookRoutineRequest(req *http.Request) bool {
	if req == nil || req.URL == nil || req.URL.Path != "/v1/community/hook" {
		return false
	}
	if req.GetBody == nil {
		return true
	}
	body, err := req.GetBody()
	if err != nil {
		return true
	}
	defer body.Close()
	var payload struct {
		Payload string `json:"payload"`
	}
	if json.NewDecoder(io.LimitReader(body, 16<<10)).Decode(&payload) != nil {
		return true
	}
	switch strings.TrimSpace(payload.Payload) {
	case "hook|pull", "hook|status":
		return true
	default:
		return false
	}
}

// logMutationRequest records one outgoing change without logging its payload.
// Replayable bodies are used only to classify bot commands, hook reads, and identifiers.
func logMutationRequest(req *http.Request) {
	if req == nil || req.URL == nil || req.Method != http.MethodPost {
		return
	}
	if mutationLogSkipped(req.URL.Path) && (req.URL.Path != "/v1/bot" || !botMutationRequest(req)) {
		return
	}
	if !mutationDebug.Load() && hookRoutineRequest(req) {
		return
	}
	identity, _ := communityRequestID(req)
	if identity.communityID != "" {
		log.Printf("client change POST %s community=%s peer=%s", mutationLogPath(req.URL.Path), mutationShortID(identity.communityID), mutationShortID(identity.peerID))
		return
	}
	log.Printf("client change POST %s", mutationLogPath(req.URL.Path))
}
