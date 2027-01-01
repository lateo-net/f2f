package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	f2fclient "f2f/internal/client"
	"f2f/internal/index"
	"f2f/internal/protocol"
)

const (
	// maxCommunityItemText is the plaintext limit enforced again after decryption.
	maxCommunityItemText = 60 << 10
	// maxCommunityItemEncryptedBody matches the server's opaque body ceiling.
	maxCommunityItemEncryptedBody = 64 << 10
	// maxCommunityItemResponse bounds a server list or report response.
	maxCommunityItemResponse = 8 << 20
)

var errCommunityItemConfigChanged = errors.New("community configuration changed")

// communityItemScope identifies one community, kind, and active/archive view.
// The structure key avoids ambiguity between community names and item kinds.
type communityItemScope struct {
	Community string
	Kind      string
	Archived  bool
}

// communityItemUI is the decrypted representation used only by the local UI.
// Body is plaintext here; it is never sent back to the server as plaintext.
type communityItemUI struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Creator     string   `json:"creator,omitempty"`
	Body        string   `json:"body"`
	Title       string   `json:"title,omitempty"`
	Options     []string `json:"options,omitempty"`
	Anonymous   bool     `json:"anonymous,omitempty"`
	Mine        bool     `json:"mine,omitempty"`
	CreatedAt   int64    `json:"created_at"`
	ArchivedAt  int64    `json:"archived_at,omitempty"`
	ReportCount int      `json:"report_count,omitempty"`
}

// communityItemPlain is the encrypted payload shared by creation and reading.
type communityItemPlain struct {
	Text    string   `json:"text"`
	Title   string   `json:"title,omitempty"`
	Options []string `json:"options,omitempty"`
}

// communityItemVotePlain is encrypted before a vote is sent. Vote -1 withdraws
// the member's previous choice; non-negative values are zero-based option indexes.
type communityItemVotePlain struct {
	Vote int `json:"vote"`
}

// communityItemReactionPlain is encrypted before a reaction is sent. On false
// withdraws the current emoji; a new emoji replaces the previous one.
type communityItemReactionPlain struct {
	Emoji string `json:"emoji"`
	On    bool   `json:"on"`
}

// communityItemVoteUI and communityItemReactionUI are decrypted only for the
// local interface. They never contain ciphertext in the page state.
type communityItemVoteUI struct {
	ItemID string `json:"item_id"`
	PeerID string `json:"peer_id"`
	Vote   int    `json:"vote"`
	At     int64  `json:"at"`
}

type communityItemReactionUI struct {
	ItemID string `json:"item_id"`
	PeerID string `json:"peer_id"`
	Emoji  string `json:"emoji"`
	On     bool   `json:"on"`
	At     int64  `json:"at"`
}

// communityItemReadResult keeps the server's active count separate from the
// number of bodies this client could decrypt.
type communityItemReadResult struct {
	Items []communityItemUI
	Count int
}

// cleanCommunityItemTitle normalizes an optional idea title. The title stays
// inside the encrypted payload; it is never sent to the server as plaintext.
func cleanCommunityItemTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if len(title) > 200 {
		return "", errors.New("idea title is too long")
	}
	return title, nil
}

// splitCommunityItemTitle derives a display title from an idea that has no
// explicit title. It takes the first sentence, or the first paragraph when the
// text has several lines, and returns the remaining text separately so it is
// not displayed twice.
func splitCommunityItemTitle(text string) (string, string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", ""
	}
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' || text[i] == '\r' {
			return strings.TrimSpace(text[:i]), strings.TrimSpace(text[i+1:])
		}
		if text[i] != '.' && text[i] != '!' && text[i] != '?' {
			continue
		}
		end := i + 1
		if end == len(text) || text[end] == ' ' || text[end] == '\t' || text[end] == '\n' || text[end] == '\r' {
			return strings.TrimSpace(text[:end]), strings.TrimSpace(text[end:])
		}
	}
	return text, ""
}

// cleanCommunityItemOptions trims and validates poll options without imposing
// a minimum count, so older items without options remain readable.
func cleanCommunityItemOptions(options []string) ([]string, error) {
	if len(options) > protocol.MaxCommunityItemPollOptions {
		return nil, errors.New("too many poll options")
	}
	out := make([]string, 0, len(options))
	seen := make(map[string]bool, len(options))
	for _, option := range options {
		option = strings.TrimSpace(option)
		if option == "" || len(option) > 200 || seen[option] {
			return nil, errors.New("invalid poll option")
		}
		seen[option] = true
		out = append(out, option)
	}
	return out, nil
}

// validateCommunityItemOptions applies the creation rules: ideas have no
// options, while a new poll needs between two and twenty distinct options.
func validateCommunityItemOptions(kind string, options []string) ([]string, error) {
	if kind == protocol.CommunityItemIdea {
		if len(options) != 0 {
			return nil, errors.New("ideas cannot have poll options")
		}
		return nil, nil
	}
	if kind != protocol.CommunityItemPoll || len(options) < 2 {
		return nil, errors.New("a poll needs at least two options")
	}
	return cleanCommunityItemOptions(options)
}

// communityItemConfigSnapshot resolves a UI community key without guessing when
// a display name is ambiguous. The returned generation is used to reject late
// responses after leave, rejoin, or a server change.
func (c *Client) communityItemConfigSnapshot(key string) (CommunityConfig, string, uint64, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	comm, ok := c.communityByIDOrName(key)
	if !ok {
		return CommunityConfig{}, "", 0, false
	}
	return comm, c.config.ServerURL, c.configGeneration, true
}

// communityItemRequest signs and sends one request. GET parameters and POST
// fields carry the same peer and community proofs; the community secret itself
// is never put in the request.
func (c *Client) communityItemRequest(comm CommunityConfig, server, method, path, payload string, body map[string]any) (int, []byte, error) {
	if c.identity == nil || server == "" {
		return 0, nil, errors.New("community item server or identity unavailable")
	}
	st, err := f2fclient.SignStampWithCommunity(comm.ID, payload, c.identity, comm.Secret)
	if err != nil {
		return 0, nil, err
	}
	fields := map[string]any{
		"community_id":        comm.ID,
		"peer_id":             c.identity.ID,
		"timestamp":           st.Timestamp,
		"signature":           st.Signature,
		"public_key":          st.PublicKey,
		"community_signature": st.CommunitySignature,
	}
	for key, value := range body {
		fields[key] = value
	}
	rawURL := strings.TrimRight(server, "/") + path
	var requestBody []byte
	if method == http.MethodGet {
		q := url.Values{}
		for key, value := range fields {
			q.Set(key, fmt.Sprint(value))
		}
		rawURL += "?" + q.Encode()
	} else {
		requestBody, err = json.Marshal(fields)
		if err != nil {
			return 0, nil, err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), communityItemHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, rawURL, bytes.NewReader(requestBody))
	if err != nil {
		return 0, nil, err
	}
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	started := time.Now()
	resp, err := communityItemHTTPClient.Do(req)
	if err != nil {
		if method == http.MethodGet {
			// Do not log the error text: it can contain the signed URL query.
			debugHTTPf("community item GET %s failed duration=%s", path, time.Since(started).Round(time.Millisecond))
		} else {
			log.Printf("community item %s %s failed duration=%s", method, path, time.Since(started).Round(time.Millisecond))
		}
		return 0, nil, err
	}
	defer resp.Body.Close()
	buf, err := io.ReadAll(io.LimitReader(resp.Body, maxCommunityItemResponse+1))
	if method == http.MethodGet {
		// Log only route metadata and timing, never signatures or ciphertext.
		debugHTTPf("community item GET %s status=%d bytes=%d duration=%s", path, resp.StatusCode, len(buf), time.Since(started).Round(time.Millisecond))
	} else {
		log.Printf("community item %s %s response status=%d bytes=%d duration=%s", method, path, resp.StatusCode, len(buf), time.Since(started).Round(time.Millisecond))
	}
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if len(buf) > maxCommunityItemResponse {
		return resp.StatusCode, nil, errors.New("community item response too large")
	}
	return resp.StatusCode, buf, nil
}

// communityItemServerError preserves the server status for the local UI while
// keeping its message bounded.
type communityItemServerError struct {
	Status  int
	Message string
}

// Error returns the bounded server message for the local UI.
func (e *communityItemServerError) Error() string { return e.Message }

// communityItemStatusError turns a non-success response into a bounded error
// without logging ciphertext or a large response body.
func communityItemStatusError(status int, buf []byte) error {
	if len(buf) > 512 {
		buf = buf[:512]
	}
	message := strings.TrimSpace(string(buf))
	if message == "" {
		message = http.StatusText(status)
	}
	return &communityItemServerError{Status: status, Message: "server rejected: " + message}
}

// readCommunityItems performs an explicitly signed active or archived read and
// decrypts each body in this client. Unreadable rows are skipped rather than
// displayed as ciphertext or allowed to block the other items.
func (c *Client) readCommunityItems(comm CommunityConfig, server, kind string, archived bool) (communityItemReadResult, error) {
	if !protocol.ValidCommunityItemKind(kind) {
		return communityItemReadResult{}, errors.New("invalid community item kind")
	}
	payload := protocol.CommunityItemReadPayload(kind, archived)
	path := "/v1/community/" + kind + "s"
	if archived {
		path += "/archives"
	}
	status, buf, err := c.communityItemRequest(comm, server, http.MethodGet, path, payload, nil)
	if err != nil {
		return communityItemReadResult{}, err
	}
	if status != http.StatusOK {
		return communityItemReadResult{}, communityItemStatusError(status, buf)
	}
	var response struct {
		Items []protocol.CommunityItemView `json:"items"`
		Count int                          `json:"count"`
	}
	if err := json.Unmarshal(buf, &response); err != nil {
		return communityItemReadResult{}, errors.New("invalid community item response")
	}
	out := make([]communityItemUI, 0, len(response.Items))
	for _, view := range response.Items {
		if view.Kind != kind || !protocol.ValidCommunityItemID(view.ID) {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(view.Body)
		if err != nil || len(raw) == 0 || len(raw) > maxCommunityItemEncryptedBody {
			continue
		}
		var plain communityItemPlain
		if err := decryptWallSecrets(comm, raw, &plain); err != nil {
			debugHTTPf("community item %s could not be decrypted", shortID(view.ID))
			continue
		}
		if plain.Text == "" || len(plain.Text) > maxCommunityItemText {
			continue
		}
		title := ""
		bodyText := plain.Text
		if kind == protocol.CommunityItemIdea {
			title, err = cleanCommunityItemTitle(plain.Title)
			if err != nil {
				continue
			}
			if title == "" {
				title, bodyText = splitCommunityItemTitle(bodyText)
			}
		}
		var options []string
		if kind == protocol.CommunityItemPoll && len(plain.Options) > 0 {
			options, err = cleanCommunityItemOptions(plain.Options)
			if err != nil {
				continue
			}
			// A one-option legacy or malformed poll remains readable, but has
			// no meaningful vote controls.
			if len(options) == 1 {
				options = nil
			}
		}
		creator := view.Creator
		if creator != "" && !protocol.ValidPeerIDHash(creator) {
			creator = ""
		}
		reportCount := view.ReportCount
		if reportCount < 0 || reportCount > 32 {
			reportCount = 0
		}
		out = append(out, communityItemUI{
			ID: view.ID, Kind: view.Kind, Creator: creator, Body: bodyText, Title: title, Options: options,
			Anonymous: view.Anonymous, Mine: view.Mine, CreatedAt: view.CreatedAt,
			ArchivedAt: view.ArchivedAt, ReportCount: reportCount,
		})
	}
	count := response.Count
	if count == 0 && len(response.Items) > 0 {
		// Older servers did not always include the count field. The item list
		// still provides a usable count for the compatibility fallback.
		count = len(response.Items)
	}
	return communityItemReadResult{Items: out, Count: count}, nil
}

// readCommunityItemReports reads the moderator-only metadata list. No item body
// or report explanation is requested.
func (c *Client) readCommunityItemReports(comm CommunityConfig, server, kind string) ([]protocol.CommunityItemReport, error) {
	payload := protocol.CommunityItemReportsPayload(kind)
	path := "/v1/community/" + kind + "s/reports"
	status, buf, err := c.communityItemRequest(comm, server, http.MethodGet, path, payload, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, communityItemStatusError(status, buf)
	}
	var response struct {
		Reports []protocol.CommunityItemReport `json:"reports"`
	}
	if err := json.Unmarshal(buf, &response); err != nil {
		return nil, errors.New("invalid community item reports response")
	}
	out := make([]protocol.CommunityItemReport, 0, len(response.Reports))
	for _, row := range response.Reports {
		if !protocol.ValidCommunityItemID(row.ItemID) || row.Kind != kind ||
			!protocol.ValidPeerIDHash(row.PeerID) || row.At <= 0 {
			continue
		}
		out = append(out, row)
		if len(out) >= 50 {
			break
		}
	}
	return out, nil
}

// refreshCommunityItemKind publishes one successful read only if the original
// server and community configuration are still current.
func (c *Client) refreshCommunityItemKind(comm CommunityConfig, server string, generation uint64, kind string, archived bool) error {
	result, err := c.readCommunityItems(comm, server, kind, archived)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		return errCommunityItemConfigChanged
	}
	if c.communityItems == nil {
		c.communityItems = make(map[communityItemScope][]communityItemUI)
	}
	if c.communityItemCounts == nil {
		c.communityItemCounts = make(map[communityItemScope]int)
	}
	scope := communityItemScope{Community: comm.ID, Kind: kind, Archived: archived}
	c.communityItems[scope] = result.Items
	if archived || !c.sawCommunityItemCounts {
		// Presence headers own active counts once they have been seen. Before
		// that, a full list is the compatibility source for older servers.
		c.communityItemCounts[scope] = result.Count
	}
	if archived {
		if c.communityItemArchiveLoaded == nil {
			c.communityItemArchiveLoaded = make(map[communityItemScope]bool)
		}
		c.communityItemArchiveLoaded[scope] = true
	}
	return nil
}

// refreshCommunityItemReports updates a moderator list, or removes a stale list
// after a role transfer. A failed read normally leaves the previous list
// untouched, except that an explicit 403 invalidates stale moderator metadata.
func (c *Client) refreshCommunityItemReports(comm CommunityConfig, server string, generation uint64, kind string) error {
	c.mu.RLock()
	moderator := c.creatorOf[comm.ID]
	c.mu.RUnlock()
	if !moderator {
		c.mu.Lock()
		if c.communityRequestCurrentLocked(comm, server, generation) {
			delete(c.communityItemReports, communityItemScope{Community: comm.ID, Kind: kind})
		}
		c.mu.Unlock()
		return nil
	}
	reports, err := c.readCommunityItemReports(comm, server, kind)
	if err != nil {
		var serverErr *communityItemServerError
		if errors.As(err, &serverErr) && serverErr.Status == http.StatusForbidden {
			c.mu.Lock()
			if c.communityRequestCurrentLocked(comm, server, generation) {
				delete(c.communityItemReports, communityItemScope{Community: comm.ID, Kind: kind})
			}
			c.mu.Unlock()
		}
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		return errCommunityItemConfigChanged
	}
	if c.communityItemReports == nil {
		c.communityItemReports = make(map[communityItemScope][]protocol.CommunityItemReport)
	}
	scope := communityItemScope{Community: comm.ID, Kind: kind}
	if c.creatorOf[comm.ID] {
		c.communityItemReports[scope] = reports
	} else {
		delete(c.communityItemReports, scope)
	}
	return nil
}

// refreshCommunityItems refreshes active items and, for a moderator, their
// report metadata. It never requests archives.
func (c *Client) refreshCommunityItems(comm CommunityConfig, server string, generation uint64, kinds ...string) error {
	c.communityItemRefreshMu.Lock()
	defer c.communityItemRefreshMu.Unlock()
	var firstErr error
	for _, kind := range kinds {
		if !protocol.ValidCommunityItemKind(kind) {
			if firstErr == nil {
				firstErr = errors.New("invalid community item kind")
			}
			continue
		}
		c.beginCommunityItemSync(comm.ID, kind)
		var kindErr error
		if err := c.refreshCommunityItemKind(comm, server, generation, kind, false); err != nil {
			kindErr = err
		}
		if err := c.refreshCommunityItemResponses(comm, server, generation, kind, false); err != nil && kindErr == nil {
			kindErr = err
		}
		// The dot follows the list and its votes or reactions. A moderator
		// report read can fail while that list is still the last good copy.
		c.noteCommunityItemSync(comm.ID, kind, kindErr)
		c.endCommunityItemSync(comm.ID, kind)
		if kindErr != nil && firstErr == nil {
			firstErr = kindErr
		}
		if err := c.refreshCommunityItemReports(comm, server, generation, kind); err != nil && firstErr == nil && !errors.Is(err, errCommunityItemConfigChanged) {
			firstErr = err
		}
	}
	return firstErr
}

// refreshAllCommunityItems refreshes every joined community from one
// configuration snapshot. Late responses are discarded by the generation check.
func (c *Client) refreshAllCommunityItems() {
	if !c.serverWorkAllowed() {
		return
	}
	c.mu.RLock()
	if c.communityItemsDisabled {
		c.mu.RUnlock()
		return
	}
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	generation := c.configGeneration
	c.mu.RUnlock()
	for _, comm := range comms {
		if comm.ID == "" {
			continue
		}
		if err := c.refreshCommunityItems(comm, server, generation, protocol.CommunityItemPoll, protocol.CommunityItemIdea); err != nil && !errors.Is(err, errCommunityItemConfigChanged) && debugLogging {
			debugHTTPf("community items refresh %s: %v", shortID(comm.ID), err)
		}
	}
}

// communityItemInitialRefresh performs one initial full read for compatibility
// with older servers that do not publish count headers. It is not a polling
// loop: later list reads happen on tab entry or after a local mutation.
func (c *Client) communityItemInitialRefresh() {
	time.Sleep(2 * time.Second)
	c.refreshAllCommunityItems()
}

// withCommunityItemMutation serializes signed sends and queues their refreshes
// in the same order. A successful send receives a completion channel; the edit
// lock is released before waiting for the previous refresh. Thus a slow refresh
// cannot block another send, and two refreshes cannot overwrite each other out
// of order. Generation checks still reject stale configuration responses.
func (c *Client) withCommunityItemMutation(comm CommunityConfig, server string, generation uint64, kind string, send func() error, refresh func() error) error {
	c.beginCommunityItemSync(comm.ID, kind)
	defer c.endCommunityItemSync(comm.ID, kind)
	var previous, done chan struct{}
	if err := func() error {
		c.communityItemEditMu.Lock()
		defer c.communityItemEditMu.Unlock()
		c.mu.RLock()
		current := c.communityRequestCurrentLocked(comm, server, generation)
		c.mu.RUnlock()
		if !current {
			return errCommunityItemConfigChanged
		}
		if err := send(); err != nil {
			return err
		}
		// Enqueue while still holding the edit lock so concurrent sends cannot
		// take their refresh turns out of order. Waiting happens after unlock.
		previous = c.communityItemRefreshTail
		done = make(chan struct{})
		c.communityItemRefreshTail = done
		return nil
	}(); err != nil {
		c.noteCommunityItemSync(comm.ID, kind, err)
		return err
	}
	if previous != nil {
		<-previous
	}
	defer close(done)
	return refresh()
}

// createCommunityItem encrypts one plaintext item and sends the signed create
// request. The server receives only the ciphertext and its hash in the signed
// payload.
func (c *Client) createCommunityItem(comm CommunityConfig, server string, generation uint64, kind, text, title string, options []string, anonymous bool) error {
	if !protocol.ValidCommunityItemKind(kind) || (kind == protocol.CommunityItemPoll && anonymous) {
		return errors.New("invalid community item creation")
	}
	if strings.TrimSpace(text) == "" || len(text) > maxCommunityItemText {
		return errors.New("invalid community item text")
	}
	if kind == protocol.CommunityItemPoll {
		title = ""
	}
	title, err := cleanCommunityItemTitle(title)
	if err != nil {
		return err
	}
	options, err = validateCommunityItemOptions(kind, options)
	if err != nil {
		return err
	}
	return c.withCommunityItemMutation(comm, server, generation, kind, func() error {
		blob, err := index.EncryptWall(comm.Secret, communityItemPlain{Text: text, Title: title, Options: options})
		if err != nil {
			return err
		}
		payload := protocol.CommunityItemCreatePayload(kind, anonymous, blob)
		body := map[string]any{
			"body":      base64.StdEncoding.EncodeToString(blob),
			"anonymous": anonymous,
		}
		status, response, err := c.communityItemRequest(comm, server, http.MethodPost, "/v1/community/"+kind, payload, body)
		if err != nil {
			return err
		}
		if status != http.StatusOK {
			return communityItemStatusError(status, response)
		}
		return nil
	}, func() error {
		if err := c.refreshCommunityItems(comm, server, generation, kind); err != nil && !errors.Is(err, errCommunityItemConfigChanged) {
			debugHTTPf("community item create refresh: %v", err)
		}
		return nil
	})
}

// communityItemAction sends an archive or delete action and refreshes the
// affected active view. A loaded archive view is refreshed too, so a deleted
// item cannot remain visible until another click.
func (c *Client) communityItemAction(comm CommunityConfig, server string, generation uint64, kind, id, action string) error {
	if !protocol.ValidCommunityItemKind(kind) || !protocol.ValidCommunityItemID(id) || !protocol.ValidCommunityItemAction(action) {
		return errors.New("invalid community item action")
	}
	return c.withCommunityItemMutation(comm, server, generation, kind, func() error {
		payload := protocol.CommunityItemActionPayload(kind, id, action)
		status, response, err := c.communityItemRequest(comm, server, http.MethodPost, "/v1/community/"+kind+"/action", payload,
			map[string]any{"id": id, "action": action})
		if err != nil {
			return err
		}
		if status != http.StatusNoContent {
			return communityItemStatusError(status, response)
		}
		return nil
	}, func() error {
		if err := c.refreshCommunityItems(comm, server, generation, kind); err != nil && !errors.Is(err, errCommunityItemConfigChanged) {
			debugHTTPf("community item action refresh: %v", err)
		}
		c.mu.RLock()
		loaded := c.communityItemArchiveLoaded[communityItemScope{Community: comm.ID, Kind: kind, Archived: true}]
		c.mu.RUnlock()
		if loaded {
			if err := c.refreshCommunityItemArchives(comm, server, generation, kind); err != nil && !errors.Is(err, errCommunityItemConfigChanged) {
				debugHTTPf("community item archive refresh: %v", err)
			}
		}
		return nil
	})
}

// reportCommunityItem sends one signed report and refreshes the active count.
func (c *Client) reportCommunityItem(comm CommunityConfig, server string, generation uint64, kind, id string) error {
	if !protocol.ValidCommunityItemKind(kind) || !protocol.ValidCommunityItemID(id) {
		return errors.New("invalid community item report")
	}
	return c.withCommunityItemMutation(comm, server, generation, kind, func() error {
		payload := protocol.CommunityItemReportPayload(kind, id)
		status, response, err := c.communityItemRequest(comm, server, http.MethodPost, "/v1/community/"+kind+"/report", payload, map[string]any{"id": id})
		if err != nil {
			return err
		}
		if status != http.StatusOK {
			return communityItemStatusError(status, response)
		}
		return nil
	}, func() error {
		if err := c.refreshCommunityItems(comm, server, generation, kind); err != nil && !errors.Is(err, errCommunityItemConfigChanged) {
			debugHTTPf("community item report refresh: %v", err)
		}
		return nil
	})
}

// ignoreCommunityItemReports sends a moderator ignore and refreshes the active
// view and report list. The item itself is not changed.
func (c *Client) ignoreCommunityItemReports(comm CommunityConfig, server string, generation uint64, kind, id string) error {
	if !protocol.ValidCommunityItemKind(kind) || !protocol.ValidCommunityItemID(id) {
		return errors.New("invalid community item report action")
	}
	return c.withCommunityItemMutation(comm, server, generation, kind, func() error {
		c.mu.RLock()
		moderator := c.creatorOf[comm.ID]
		c.mu.RUnlock()
		if !moderator {
			return errors.New("not moderator")
		}
		payload := protocol.CommunityItemIgnorePayload(kind, id)
		status, response, err := c.communityItemRequest(comm, server, http.MethodPost, "/v1/community/"+kind+"/report/ignore", payload, map[string]any{"id": id})
		if err != nil {
			return err
		}
		if status != http.StatusOK {
			return communityItemStatusError(status, response)
		}
		return nil
	}, func() error {
		if err := c.refreshCommunityItems(comm, server, generation, kind); err != nil && !errors.Is(err, errCommunityItemConfigChanged) {
			debugHTTPf("community item ignore refresh: %v", err)
		}
		return nil
	})
}

// refreshCommunityItemArchives loads archives only when the UI explicitly asks
// for them. The loaded flag is set only after a successful read.
func (c *Client) refreshCommunityItemArchives(comm CommunityConfig, server string, generation uint64, kind string) error {
	c.communityItemRefreshMu.Lock()
	defer c.communityItemRefreshMu.Unlock()
	c.beginCommunityItemSync(comm.ID, kind)
	defer c.endCommunityItemSync(comm.ID, kind)
	err := c.refreshCommunityItemKind(comm, server, generation, kind, true)
	if err == nil {
		err = c.refreshCommunityItemResponses(comm, server, generation, kind, true)
	}
	c.noteCommunityItemSync(comm.ID, kind, err)
	return err
}

// refreshCommunityItemsForKey is the local UI entry point for an active refresh.
func (c *Client) refreshCommunityItemsForKey(key string) error {
	comm, server, generation, ok := c.communityItemConfigSnapshot(key)
	if !ok {
		return errors.New("unknown community")
	}
	return c.refreshCommunityItems(comm, server, generation, protocol.CommunityItemPoll, protocol.CommunityItemIdea)
}

// refreshCommunityItemArchivesForKey is the local UI entry point for an
// explicit archive request.
func (c *Client) refreshCommunityItemArchivesForKey(key, kind string) error {
	comm, server, generation, ok := c.communityItemConfigSnapshot(key)
	if !ok {
		return errors.New("unknown community")
	}
	if !protocol.ValidCommunityItemKind(kind) {
		return errors.New("invalid community item kind")
	}
	return c.refreshCommunityItemArchives(comm, server, generation, kind)
}

// communityItemMutationSnapshot resolves and validates a local UI mutation
// request without holding c.mu during network I/O.
func (c *Client) communityItemMutationSnapshot(key, kind, id, action string) (CommunityConfig, string, uint64, error) {
	comm, server, generation, ok := c.communityItemConfigSnapshot(key)
	if !ok {
		return CommunityConfig{}, "", 0, errors.New("unknown community")
	}
	if !protocol.ValidCommunityItemKind(kind) || (id != "" && !protocol.ValidCommunityItemID(id)) ||
		(action != "" && !protocol.ValidCommunityItemAction(action)) {
		return CommunityConfig{}, "", 0, errors.New("invalid community item request")
	}
	return comm, server, generation, nil
}
