package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"f2f/filters"
	f2fclient "f2f/internal/client"
	"f2f/internal/i18n"
	"f2f/internal/imageutil"
	"f2f/internal/protocol"
)

var (
	errWallBlocked    = errors.New("wall_blocked")
	errWallBanned     = errors.New("wall_banned")
	errWallReviewDown = errors.New("wall_review_down")
)

// botCommand reports a slash command the assistant handles as a command.
// Those lines are not masked, so a name passed to /claim stays intact.
func botCommand(msg string) bool {
	t := strings.ToLower(strings.TrimSpace(msg))
	switch t {
	case "/help", "help", "/peers", "/status", "/diag", "/clear":
		return true
	default:
		if t == "/claim" || strings.HasPrefix(t, "/claim ") || t == "/info" || strings.HasPrefix(t, "/info ") {
			return true
		}
		for _, action := range []string{"mute", "unmute", "silence", "kick", "ban", "unban", "abdicate"} {
			if t == "/"+action || strings.HasPrefix(t, "/"+action+" ") {
				return true
			}
		}
		return false
	}
}

// maskChat hides banned words in a chat message, using only the list of the interface language.
// communityID selects the moderator's choice when one is stored. An empty id follows the server flag.
// A file offer is a protocol line, not prose, so its name is left as the sender wrote it.
// When the text actually changes, an italic note in the interface language says why.
func (c *Client) maskChat(communityID, text string) string {
	if fileOffer(text) {
		return text
	}
	c.mu.RLock()
	lang := c.config.Language
	on := c.wordsOn(communityID)
	c.mu.RUnlock()
	if !on {
		return text
	}
	masked := filters.Mask(lang, text)
	if masked == text {
		return text
	}
	note := filterNote(lang)
	if note == "" || strings.Contains(masked, note) {
		return masked
	}
	return masked + "\n\n*" + note + "*"
}

// filterNote is the italic line appended when words were hidden.
// It is in the interface language. The sentence itself must not contain a banned word,
// or the next mask would hide the explanation.
func filterNote(lang string) string {
	return strings.TrimSpace(i18n.T(lang, "filter_note"))
}

// fileOffer reports a private file offer: FILEOFFER, a name, a size.
// Incoming offers are still recognized so an old line is not treated as chat.
func fileOffer(text string) bool {
	rest, ok := strings.CutPrefix(text, "FILEOFFER ")
	if !ok {
		return false
	}
	name, size, ok := strings.Cut(rest, " ")
	if !ok || name == "" || strings.ContainsAny(name, " /") {
		return false
	}
	_, err := strconv.Atoi(size)
	return err == nil
}

// wallProse is the text the model is asked to judge.
// The image marker is not sent: the server would only see base64.
func wallProse(text string) string {
	text = imageutil.SanitizeMessage(text)
	if i := strings.Index(text, "\n[[img:"); i >= 0 {
		return strings.TrimSpace(text[:i])
	}
	if strings.HasPrefix(text, "[[img:") {
		return ""
	}
	return strings.TrimSpace(text)
}

// postReviewedWall publishes one wall message from the composer after the text policy, when the LLM is up.
// warn is true when the message was published and the author should be told.
// A missed check refuses the post: the badge said the model would read it.
// Leave notices, role transfers and forge lines call postWall and are not reviewed.
// A batch of forge lines would otherwise wait on the model once per line.
func (c *Client) postReviewedWall(communityID, text string) (bool, error) {
	c.mu.RLock()
	comm, joined := c.communityByID(communityID)
	server := c.config.ServerURL
	generation := c.configGeneration
	c.mu.RUnlock()
	if !joined {
		return false, fmt.Errorf("communauté inconnue")
	}
	if c.isWallBanned(comm.ID) {
		return false, errWallBanned
	}
	action, ticket, err := c.judgeWall(comm.ID, text)
	if err != nil {
		return false, err
	}
	switch action {
	case "censor":
		return false, errWallBlocked
	case "ban":
		if !c.markWallBannedForConfig(comm, server, generation) {
			return false, fmt.Errorf("community configuration changed")
		}
		return false, errWallBanned
	case "unavailable":
		return false, errWallReviewDown
	case "warn":
		if err := c.postWallForConfig(comm, server, generation, text); err != nil {
			return false, err
		}
		// The post is already published. A missing ticket, or a report that
		// cannot be queued, still leaves the author's warning in place.
		c.reportWarnedWall(comm, server, generation, text, ticket)
		return true, nil
	}
	return false, c.postWallForConfig(comm, server, generation, text)
}

// judgeWall asks the server to classify the prose.
// When an endpoint is configured, the server decides whether the community policy can run.
// An empty prose (image only) is allow. The text is not logged.
func (c *Client) judgeWall(communityID, text string) (string, string, error) {
	c.mu.RLock()
	configured := c.ollamaOn
	server := c.config.ServerURL
	c.mu.RUnlock()
	if !configured || server == "" {
		return "allow", "", nil
	}
	prose := wallProse(text)
	if prose == "" {
		return "allow", "", nil
	}
	action, ticket, err := c.askWallReview(server, communityID, prose, "post")
	if err != nil {
		short := communityID
		if len(short) > 8 {
			short = short[:8]
		}
		log.Printf("wall review %s: %v", short, err)
		return "", "", errWallReviewDown
	}
	return action, ticket, nil
}

// wallReviewTimeout is how long the client waits for a short wall review.
// The server cap is 128s; these eight extra seconds cover the trip back.
const wallReviewTimeout = 136 * time.Second

// askWallReview signs the hash of the prose and reads the action.
// The call can wait on the model, so it uses its own timeout, longer than the usual server client.
func (c *Client) askWallReview(server, communityID, prose, purpose string) (string, string, error) {
	c.mu.RLock()
	comm, joined := c.communityByID(communityID)
	c.mu.RUnlock()
	if !joined || comm.Secret == "" || c.identity == nil {
		return "", "", errWallReviewDown
	}
	payload := protocol.ModeratePurposePayload(prose, purpose)
	st, err := f2fclient.SignStampWithCommunity(communityID, payload, c.identity, comm.Secret)
	if err != nil {
		return "", "", err
	}
	body := map[string]any{
		"text":                prose,
		"purpose":             purpose,
		"community_id":        communityID,
		"peer_id":             c.identity.ID,
		"timestamp":           st.Timestamp,
		"signature":           st.Signature,
		"public_key":          st.PublicKey,
		"community_signature": st.CommunitySignature,
	}
	b, err := json.Marshal(body)
	if err != nil {
		return "", "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), wallReviewTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/v1/moderate-text", bytes.NewReader(b))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	hc := &http.Client{Timeout: wallReviewTimeout, Transport: f2fclient.WrapRejoinTransport(http.DefaultTransport)}
	resp, err := hc.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return "", "", errors.New(strings.TrimSpace(string(msg)))
	}
	var out struct {
		Action string `json:"action"`
		Ticket string `json:"ticket"`
	}
	if json.Unmarshal(msg, &out) != nil || out.Action == "" {
		return "", "", errors.New("bad review")
	}
	return out.Action, out.Ticket, nil
}

// writePlain sends a short token the page maps to a translated notice.
// http.Error would append a newline and the page would not recognize the token.
func writePlain(w http.ResponseWriter, status int, token string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, token)
}
