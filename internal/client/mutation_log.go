package client

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
)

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

// logMutationRequest records one outgoing change without logging its payload.
// Replayable bodies are used only to classify bot commands and read identifiers.
func logMutationRequest(req *http.Request) {
	if req == nil || req.URL == nil || req.Method != http.MethodPost {
		return
	}
	if mutationLogSkipped(req.URL.Path) && (req.URL.Path != "/v1/bot" || !botMutationRequest(req)) {
		return
	}
	identity, _ := communityRequestID(req)
	if identity.communityID != "" {
		log.Printf("client change POST %s community=%s peer=%s", mutationLogPath(req.URL.Path), mutationShortID(identity.communityID), mutationShortID(identity.peerID))
		return
	}
	log.Printf("client change POST %s", mutationLogPath(req.URL.Path))
}
