package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"f2f"
	"f2f/internal/client"
	"f2f/internal/files"
	"f2f/internal/i18n"
	"f2f/internal/imageutil"
	"f2f/internal/markdown"
	"f2f/internal/session"
)

// handleMessage routes one decrypted peer frame. The compatibility entry point
// is used by relay frames and focused callers; direct network frames use
// handleMessageForSession so the exact carrying connection is retained.
func (c *Client) handleMessage(from, communityID string, raw []byte) {
	c.handleMessageForSession(from, communityID, raw, nil)
}

// handleMessageForSession routes one frame and binds every state-changing
// handler to sec when it came from a direct connection. A replaced connection
// cannot have its old frames dispatched into the new session's community.
func (c *Client) handleMessageForSession(from, communityID string, raw []byte, sec *session.SecureConn) {
	// Both direct frames and encrypted relay frames must come from a peer in
	// the current member list. Do not acknowledge or process a revoked sender.
	c.mu.RLock()
	admitted := c.peerAdmittedLocked(from, communityID) && c.directFrameAllowedLocked(from, communityID, sec)
	c.mu.RUnlock()
	if !admitted {
		return
	}
	if id, ok := isDeliveryAck(raw); ok {
		c.acknowledgeChatDeliveryForSession(from, communityID, id, sec)
		return
	}
	if id, payload, ok := deliveryPayload(raw); ok {
		c.acceptChatDeliveryForSession(from, communityID, id, payload, sec)
		return
	}
	c.mu.RLock()
	if c.muted[from] || !c.directFrameAllowedLocked(from, communityID, sec) {
		c.mu.RUnlock()
		return
	}
	c.mu.RUnlock()
	// Fast path: binary data chunk
	if name, offset, data, eof, ok := files.DecodeBinaryData(raw); ok {
		c.handleBinaryDataForSession(from, communityID, name, offset, data, eof, sec)
		return
	}
	typ, payload, err := files.Decode(raw)
	if err != nil {
		// fallback to plain chat
		c.handleChatForSession(from, communityID, raw, sec)
		return
	}
	if c.handleServerSightFrame(from, communityID, typ, payload, sec) {
		return
	}
	if c.handleDirectoryFrame(from, communityID, typ, payload, sec) {
		return
	}
	switch typ {
	case "CHAT", "PM":
		c.handleChatForSession(from, communityID, raw, sec)
	case "PROFILE":
		c.handleProfileForSession(from, communityID, payload, sec)
	case "WALL":
		// Wall text is deliberately ignored; the server chain is authoritative.
		c.handleWall(from, communityID, raw)
	case "SEARCH":
		c.handleSearchForSession(from, communityID, payload, sec)
	case "SEARCH_RESP":
		c.handleSearchRespForSession(from, communityID, payload, sec)
	case "GET":
		c.handleGetForSession(from, communityID, payload, sec)
	case "VOICE":
		// Voice signaling may use a direct session, never the relay path.
		c.handleDirectVoiceFrame(from, communityID, payload, sec)
	default:
		log.Printf("unknown msg type %s from %s", typ, shortID(from))
	}
}

// relayFrameAllowed reports whether raw is a frame kind that RelayMessage can
// emit. Relay has no file-transfer or search path, and malformed frames must not
// fall through to the plain-chat fallback in handleMessage.
func relayFrameAllowed(raw []byte) bool {
	if len(raw) == 0 || raw[0] == files.TypeData {
		return false
	}
	if _, ok := isDeliveryAck(raw); ok {
		return true
	}
	if _, payload, ok := deliveryPayload(raw); ok {
		wire := string(payload)
		return strings.HasPrefix(wire, "CHAT ") || strings.HasPrefix(wire, "PM ")
	}
	typ, _, err := files.Decode(raw)
	if err != nil {
		return false
	}
	switch typ {
	case "CHAT", "PM", "PROFILE", "WALL":
		return true
	default:
		return false
	}
}

// handleRelayMessage routes only the chat/profile/wall/delivery frames that
// RelayMessage can send. The common handler performs the community admission
// checks; rejected frames never reach its binary or file-transfer paths.
func (c *Client) handleRelayMessage(from, communityID string, raw []byte) {
	if !relayFrameAllowed(raw) {
		return
	}
	c.handleMessage(from, communityID, raw)
}

// prepareChatMessage validates and sanitizes one chat wire message. The boolean
// result reports whether it is a private message; the last result reports whether
// the message is nonempty and therefore safe to store.
func (c *Client) prepareChatMessage(communityID string, raw []byte) (text string, pm, ok bool) {
	text = string(raw)
	if len(text) > 3 && text[:3] == "PM " {
		pm = true
		text = text[3:]
	} else if len(text) > 5 && text[:5] == "CHAT " {
		text = text[5:]
	}
	text = c.maskChat(communityID, imageutil.SanitizeMessage(text))
	if strings.TrimSpace(text) == "" {
		return "", false, false
	}
	return text, pm, true
}

// storeChatLocked appends an already validated chat message. The caller holds
// c.mu for writing and has checked that the sender is admitted to communityID.
func (c *Client) storeChatLocked(from, communityID, text string, pm bool) {
	if pm {
		if c.pm == nil {
			c.pm = map[string][]ChatMsg{}
		}
		c.pm[from] = append(c.pm[from], ChatMsg{
			From:        from,
			CommunityID: communityID,
			Peer:        from,
			Text:        text,
			TS:          time.Now().Unix(),
			PM:          true,
		})
		if len(c.pm[from]) > 200 {
			c.pm[from] = c.pm[from][len(c.pm[from])-200:]
		}
		return
	}
	c.chat[communityID] = append(c.chat[communityID], ChatMsg{
		From:        from,
		CommunityID: communityID,
		Text:        text,
		TS:          time.Now().Unix(),
		PM:          false,
	})
	// keep last 200 messages for live chat
	if len(c.chat[communityID]) > 200 {
		c.chat[communityID] = c.chat[communityID][len(c.chat[communityID])-200:]
	}
}

// logChatMessage writes one chat line. sent selects "to" for a local send and
// "from" for a received message. A salon send names the community, not each
// recipient. Without debug, the message text is omitted. Debug keeps a short excerpt.
func (c *Client) logChatMessage(peerID, communityID, text string, pm, sent bool) {
	kind := "broadcast message"
	if pm {
		kind = "private message"
	}
	dir := "from"
	if sent {
		dir = "to"
	}
	line := kind + " " + dir
	if sent && !pm {
		line += " [" + shortID(communityID) + "]"
	} else {
		line += " " + shortID(peerID) + " [" + shortID(communityID) + "]"
	}
	if debugLogging {
		line += ": " + briefText(text)
	}
	log.Print(line)
}

// handleChat stores an incoming room message or private message. Admission is
// checked again while storing so a revoked peer cannot race the initial route check.
// Private messages are kept per peer so the private-chat tab can show one thread.
func (c *Client) handleChat(from, communityID string, raw []byte) bool {
	return c.handleChatForSession(from, communityID, raw, nil)
}

// handleChatForSession stores a chat only while the supplying direct session is
// still current. The check shares the critical section with admission and the
// actual room/PM mutation.
func (c *Client) handleChatForSession(from, communityID string, raw []byte, sec *session.SecureConn) bool {
	text, pm, ok := c.prepareChatMessage(communityID, raw)
	if !ok {
		return false
	}
	c.mu.Lock()
	if !c.peerAdmittedLocked(from, communityID) || c.muted[from] || !c.directFrameAllowedLocked(from, communityID, sec) {
		c.mu.Unlock()
		return false
	}
	c.storeChatLocked(from, communityID, text, pm)
	c.mu.Unlock()
	c.logChatMessage(from, communityID, text, pm, false)
	return true
}

// briefText keeps a log line readable when the message carries an image.
func briefText(s string) string {
	if i := strings.Index(s, "[[img:"); i >= 0 {
		s = strings.TrimSpace(s[:i])
		if s == "" {
			s = "[image]"
		} else {
			s += " [image]"
		}
	}
	if len(s) > 180 {
		s = s[:180] + "…"
	}
	return s
}

// broadcastChat sends a room message to connected peers and keeps a local copy.
// Queueing and the local echo share one critical section: a leave cannot remove
// the old configuration between those two writes and then be undone by this one.
func (c *Client) broadcastChat(communityID, text string) error {
	text = c.maskChat(communityID, imageutil.SanitizeMessage(text))
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("message vide")
	}
	wire := "CHAT " + text
	c.mu.RLock()
	var comm CommunityConfig
	found := false
	for _, candidate := range c.config.Communities {
		if candidate.ID == communityID {
			comm = candidate
			found = true
			break
		}
	}
	server := c.config.ServerURL
	generation := c.configGeneration
	peers := make(map[string]bool, len(c.peers[communityID])+len(c.conns))
	for _, peer := range c.peers[communityID] {
		peers[peer.PeerID] = true
	}
	c.mu.RUnlock()
	if !found {
		return fmt.Errorf("community is unavailable")
	}
	recipients := make([]string, 0, len(peers))
	for peer := range peers {
		recipients = append(recipients, peer)
	}
	c.mu.Lock()
	id, err := c.queueChatDeliveriesLocked(comm, server, generation, wire, recipients)
	if err == nil {
		c.chat[communityID] = append(c.chat[communityID], ChatMsg{
			From:           c.identity.ID,
			CommunityID:    communityID,
			Text:           text,
			TS:             time.Now().Unix(),
			PM:             false,
			DeliveryID:     id,
			DeliveryStatus: deliveryStatus(id),
		})
		if len(c.chat[communityID]) > 200 {
			c.chat[communityID] = c.chat[communityID][len(c.chat[communityID])-200:]
		}
	}
	c.mu.Unlock()
	if err != nil {
		return err
	}
	if err := c.persistChatOutbox(); err != nil {
		log.Printf("save pending chat messages: %v", err)
	}
	for _, peer := range recipients {
		c.sendPendingChatToPeer(peer)
	}
	c.logChatMessage("", communityID, text, false, true)
	return nil
}

// sendPM delivers a private message and keeps a local copy of it.
// communityID picks the word-list choice and the community secret used if the
// direct link was opened for another community. An empty or unknown id is refused
// so the message cannot be sealed with a different community's secret.
func (c *Client) sendPM(communityID, peerID, text string) error {
	text = c.maskChat(communityID, imageutil.SanitizeMessage(text))
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("message vide")
	}
	wire := "PM " + text
	c.mu.RLock()
	var comm CommunityConfig
	found := false
	for _, candidate := range c.config.Communities {
		if candidate.ID == communityID {
			comm = candidate
			found = true
			break
		}
	}
	server := c.config.ServerURL
	generation := c.configGeneration
	c.mu.RUnlock()
	if !found || comm.Secret == "" {
		return fmt.Errorf("community is unavailable for queued private message")
	}
	c.mu.Lock()
	id, err := c.queueChatDeliveriesLocked(comm, server, generation, wire, []string{peerID})
	if err == nil {
		c.appendPMLocked(comm.ID, peerID, c.identity.ID, text, id)
	}
	c.mu.Unlock()
	if err != nil {
		return err
	}
	if err := c.persistChatOutbox(); err != nil {
		log.Printf("save pending chat messages: %v", err)
	}
	c.sendPendingChatToPeer(peerID)
	c.logChatMessage(peerID, comm.ID, text, true, true)
	return nil
}

// appendPMLocked stores one private message in the thread with peerID and tags
// it with the community that owns the conversation. The caller holds c.mu.
func (c *Client) appendPMLocked(communityID, peerID, from, text string, deliveryID ...string) {
	if c.pm == nil {
		c.pm = map[string][]ChatMsg{}
	}
	msg := ChatMsg{
		From:        from,
		CommunityID: communityID,
		Peer:        peerID,
		Text:        text,
		TS:          time.Now().Unix(),
		PM:          true,
	}
	if len(deliveryID) > 0 && deliveryID[0] != "" {
		msg.DeliveryID = deliveryID[0]
		msg.DeliveryStatus = "pending"
	}
	c.pm[peerID] = append(c.pm[peerID], msg)
	if len(c.pm[peerID]) > 200 {
		c.pm[peerID] = c.pm[peerID][len(c.pm[peerID])-200:]
	}
}

// appendPM stores one private message in the thread with peerID. from is the
// author: the local peer, the remote peer, or "bot"; deliveryID is optional for
// queued sends.
func (c *Client) appendPM(communityID, peerID, from, text string, deliveryID ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.appendPMLocked(communityID, peerID, from, text, deliveryID...)
}

// clearBotChatLocked drops only the assistant thread owned by communityID.
// Other communities, private threads, the room, and the wall stay. The caller
// holds c.mu for writing.
func (c *Client) clearBotChatLocked(communityID string) {
	messages := c.pm["bot"]
	kept := messages[:0]
	for _, message := range messages {
		if message.CommunityID != communityID {
			kept = append(kept, message)
		}
	}
	if len(kept) == 0 {
		delete(c.pm, "bot")
		return
	}
	c.pm["bot"] = kept
}

// clearBotChat drops only the assistant thread owned by communityID.
func (c *Client) clearBotChat(communityID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clearBotChatLocked(communityID)
}

// clearBotChatForConfig clears a bot thread only if its community snapshot is
// still current, preventing a late command from clearing a rejoined room.
func (c *Client) clearBotChatForConfig(comm CommunityConfig, server string, generation uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if comm.ID != "" && !c.communityRequestCurrentLocked(comm, server, generation) {
		return false
	}
	c.clearBotChatLocked(comm.ID)
	return true
}

// clearCommand reports the exact assistant command that empties its own thread.
func clearCommand(msg string) bool {
	return strings.EqualFold(strings.TrimSpace(msg), "/clear")
}

// runPeerActionCommand handles local mute controls and moderator actions sent
// through the bot chat. Targets resolve by peer-ID prefix or by a unique exact
// nickname in the open community; ambiguous targets are rejected.
func (c *Client) runPeerActionCommand(communityID, message string) (string, bool) {
	trimmed := strings.TrimSpace(message)
	parts := strings.Fields(trimmed)
	if len(parts) == 0 {
		return "", false
	}
	action := strings.TrimPrefix(strings.ToLower(parts[0]), "/")
	switch action {
	case "mute", "unmute", "silence", "kick", "ban", "unban", "abdicate":
	default:
		return "", false
	}
	c.mu.RLock()
	lang := c.config.Language
	c.mu.RUnlock()
	commandEnd := strings.IndexAny(trimmed, " \t\r\n")
	if commandEnd < 0 || strings.TrimSpace(trimmed[commandEnd:]) == "" {
		return i18n.T(lang, "mod_cmd_usage"), true
	}
	query := strings.TrimSpace(trimmed[commandEnd:])
	c.mu.RLock()
	requiresModerator := action != "mute" && action != "unmute"
	if communityID == "" || (requiresModerator && !c.creatorOf[communityID]) {
		c.mu.RUnlock()
		return i18n.T(lang, "mod_cmd_no_rights"), true
	}
	peers := append([]PeerView(nil), c.peers[communityID]...)
	mutedPeers := make([]string, 0, len(c.muted))
	if action == "unmute" {
		for id, muted := range c.muted {
			if muted {
				mutedPeers = append(mutedPeers, id)
			}
		}
	}
	server := c.config.ServerURL
	self := c.identity.ID
	c.mu.RUnlock()
	var target string
	matched := make(map[string]bool)
	if validHexID(query) {
		prefix := strings.ToLower(query)
		for _, peer := range peers {
			if strings.HasPrefix(strings.ToLower(peer.PeerID), prefix) {
				matched[peer.PeerID] = true
			}
		}
		for _, peerID := range mutedPeers {
			if strings.HasPrefix(strings.ToLower(peerID), prefix) {
				matched[peerID] = true
			}
		}
	}
	if action == "unban" && len(matched) == 0 && validHexID(query) && len(query) >= 8 {
		target = strings.ToLower(query)
	}
	if len(matched) == 0 {
		for _, peer := range peers {
			if peer.Name != "" && strings.EqualFold(strings.TrimSpace(peer.Name), query) {
				matched[peer.PeerID] = true
			}
		}
	}
	if len(matched) > 1 {
		return i18n.T(lang, "mod_cmd_ambiguous"), true
	}
	for id := range matched {
		target = id
	}
	if target == "" {
		return i18n.T(lang, "mod_cmd_not_found"), true
	}
	if target == self {
		return i18n.T(lang, "mod_cmd_self"), true
	}
	if action == "mute" || action == "unmute" {
		c.mu.Lock()
		if requiresModerator && !c.creatorOf[communityID] {
			c.mu.Unlock()
			return i18n.T(lang, "mod_cmd_no_rights"), true
		}
		if c.muted == nil {
			c.muted = make(map[string]bool)
		}
		muted := action == "mute"
		if muted {
			c.muted[target] = true
		} else {
			delete(c.muted, target)
		}
		c.mu.Unlock()
		key := "mod_cmd_unmuted"
		if muted {
			key = "mod_cmd_muted"
		}
		return strings.ReplaceAll(i18n.T(lang, key), "{peer}", target[:min(8, len(target))]), true
	}
	var err error
	if action == "abdicate" {
		err = c.transferCommunity(communityID, target)
	} else {
		err = client.Moderate(server, communityID, action, target, c.identity)
	}
	if err != nil {
		return strings.ReplaceAll(i18n.T(lang, "mod_cmd_failed"), "{error}", err.Error()), true
	}
	label := i18n.T(lang, action)
	reply := strings.ReplaceAll(i18n.T(lang, "mod_cmd_applied"), "{action}", label)
	return strings.ReplaceAll(reply, "{peer}", target[:min(8, len(target))]), true
}

// handleChatList returns the local chat history.
func (c *Client) handleChatList(w http.ResponseWriter, r *http.Request) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(c.chat)
}

// handleSend posts a private message or a room line.
func (c *Client) handleSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Community string `json:"community"`
		Text      string `json:"text"`
		To        string `json:"to"` // empty = broadcast chat
	}
	if err := decodeJSON(r, 1<<20, &req); err != nil || strings.TrimSpace(req.Text) == "" {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	var cid string
	c.mu.RLock()
	if comm, ok := c.communityByIDOrName(req.Community); ok {
		cid = comm.ID
	}
	c.mu.RUnlock()
	if cid == "" {
		http.Error(w, "unknown community", http.StatusBadRequest)
		return
	}
	if req.To != "" {
		if err := c.sendPM(cid, req.To, req.Text); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	} else {
		if err := c.broadcastChat(cid, req.Text); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleBotUI answers one assistant message from the local page.
func (c *Client) handleBotUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Community string `json:"community"`
		Message   string `json:"message"`
		Profile   string `json:"profile"`
	}
	if err := decodeJSON(r, 16<<10, &req); err != nil || req.Message == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	// Resolve the community before dispatching any bot or moderation command.
	// Falling back to the first joined community would turn a stale or unknown
	// request into an action in a different community.
	c.mu.RLock()
	lang := c.config.Language
	server := c.config.ServerURL
	var cid, commName string
	var comm CommunityConfig
	var generation uint64
	if req.Community != "" {
		resolved, ok := c.communityByIDOrName(req.Community)
		if !ok {
			c.mu.RUnlock()
			http.Error(w, "unknown community", http.StatusBadRequest)
			return
		}
		comm = resolved
		cid, commName = comm.ID, comm.Name
	} else if len(c.config.Communities) != 0 {
		c.mu.RUnlock()
		http.Error(w, "community required", http.StatusBadRequest)
		return
	}
	generation = c.configGeneration
	c.mu.RUnlock()

	if clearCommand(req.Message) {
		if !c.clearBotChatForConfig(comm, server, generation) {
			http.Error(w, "community configuration changed", http.StatusConflict)
			return
		}
		if cid != "" && server != "" {
			// The window is already empty. The model context is empty only after the server confirms.
			if err := client.DropBotMemory(server, cid, lang, c.identity); err != nil {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(http.StatusBadGateway)
				_, _ = io.WriteString(w, "context")
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"reply": ""})
		return
	}
	adminReply, adminCommand := c.runPeerActionCommand(cid, req.Message)
	streaming := strings.Contains(r.Header.Get("Accept"), "application/x-ndjson") && !adminCommand && !botCommand(req.Message)
	var streamEncoder *json.Encoder
	var streamFlusher http.Flusher
	if streaming {
		streamEncoder = json.NewEncoder(w)
		streamFlusher, _ = w.(http.Flusher)
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-transform")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
	}
	writeStreamEvent := func(event map[string]any) error {
		if cid != "" {
			c.mu.RLock()
			current := c.communityRequestCurrentLocked(comm, server, generation)
			c.mu.RUnlock()
			if !current {
				return fmt.Errorf("community configuration changed")
			}
		}
		if err := streamEncoder.Encode(event); err != nil {
			return err
		}
		if streamFlusher != nil {
			streamFlusher.Flush()
		}
		return nil
	}
	if !botCommand(req.Message) {
		req.Message = c.maskChat(cid, req.Message)
	}
	var reply string
	var commandRTT time.Duration
	if adminCommand {
		reply = adminReply
	} else if cid == "" {
		reply = c.localBot(lang, req.Message)
	} else if name, claim := claimTarget(req.Message); claim && name != "" && !strings.EqualFold(name, commName) && !strings.EqualFold(name, cid) {
		// The request is already bound to the open community. A different name must not claim it by surprise.
		reply = i18n.Dict(lang)["claim_wrong_community"]
	} else {
		started := time.Now()
		var got string
		var err error
		if streaming {
			var raw strings.Builder
			nextPreview := 16
			got, err = client.AskBotProfileStreamContext(r.Context(), server, cid, req.Message, lang, req.Profile, c.identity, func(chunk string) error {
				raw.WriteString(chunk)
				if raw.Len() < nextPreview || raw.Len() > maxBotStreamPreview {
					return nil
				}
				nextPreview = raw.Len() + 16
				return writeStreamEvent(map[string]any{"text": c.maskChat(cid, raw.String())})
			})
		} else {
			got, err = client.AskBotProfile(server, cid, req.Message, lang, req.Profile, c.identity)
		}
		commandRTT = time.Since(started)
		if err != nil {
			if status, httpErr := client.HTTPStatus(err); httpErr {
				c.noteServerHTTPStatus(status)
				var message string
				if status == http.StatusTooManyRequests {
					message = i18n.T(lang, "bot_rate_limited")
				} else {
					message = strings.ReplaceAll(i18n.T(lang, "bot_http_error"), "{status}", fmt.Sprintf("%d", status))
				}
				if req.Profile == "expert" {
					if streaming {
						_ = writeStreamEvent(map[string]any{"error": message})
						return
					}
					http.Error(w, message, http.StatusBadGateway)
					return
				}
				reply = message
				commandRTT = 0
			} else if req.Profile == "expert" {
				if streaming {
					_ = writeStreamEvent(map[string]any{"error": err.Error()})
					return
				}
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			} else {
				reply = c.localBot(lang, req.Message)
				commandRTT = 0
			}
		} else {
			reply = got
		}
	}
	if isDiagQuery(req.Message) {
		reply = strings.TrimRight(reply, "\n") + "\n\n" + c.localDiag(commandRTT)
	}
	reply = c.maskChat(cid, reply)
	appendBotExchange := func() bool {
		if cid == "" {
			c.appendPM(cid, "bot", c.identity.ID, req.Message)
			c.appendPM(cid, "bot", "bot", reply)
			return true
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if !c.communityRequestCurrentLocked(comm, server, generation) {
			return false
		}
		// Keep both local echoes in the same configuration critical section.
		c.appendPMLocked(cid, "bot", c.identity.ID, req.Message)
		c.appendPMLocked(cid, "bot", "bot", reply)
		return true
	}
	if !appendBotExchange() {
		if streaming {
			return
		}
		http.Error(w, "community configuration changed", http.StatusConflict)
		return
	}
	if streaming {
		_ = writeStreamEvent(map[string]any{"text": reply, "done": true})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"reply": reply})
}

// localBot answers when the server cannot.
func (c *Client) localBot(lang, msg string) string {
	lower := strings.ToLower(strings.TrimSpace(msg))
	switch {
	case lower == "/wall" || strings.Contains(lower, "mur") || strings.Contains(lower, "résumé"):
		c.mu.RLock()
		var total int
		for _, msgs := range c.wall {
			total += len(msgs)
		}
		c.mu.RUnlock()
		return fmt.Sprintf("Le mur permanent contient actuellement %d message(s) au total (toutes communautés). Consulte la section Wall ou GET /wall.", total)
	case lower == "/help":
		return i18n.T(lang, "bot_help")
	case lower == "/status":
		return markdown.Table([]string{"Indicateur", "Valeur"}, [][]string{
			{"Serveur", "injoignable"},
			{"État", "L'état et la mémoire des index ne peuvent pas être lus. Réessaie quand le bandeau est vert."},
		})
	case lower == "/info":
		return markdown.Table([]string{"Commande", "Description"}, [][]string{
			{"/info api", "Endpoints principaux"},
			{"/info part", "Partitions"},
			{"/info mem", "Mémoire"},
			{"/info gpu", "Cartes graphiques"},
			{"/info load", "Charge et durée de fonctionnement"},
			{"/info temp", "Températures des capteurs"},
			{"/info llm", "État, modèles configurés et modèle audio"},
		})
	case guides.InfoAPICommand(msg):
		// The protocol table is compiled into the client, so this reading
		// does not need the server. The other /info commands do.
		return guides.InfoAPIReply(msg)
	case strings.HasPrefix(lower, "/info "):
		return "Le serveur est injoignable : ces lectures ne peuvent pas être faites."
	case isDiagQuery(msg):
		return "Diagnostic : le serveur est injoignable. Vérifie l'adresse dans Paramètres."
	case lower == "/claim" || strings.HasPrefix(lower, "/claim "):
		return "Le serveur est injoignable : le rôle de modérateur ne peut pas être pris tant que le bandeau n'est pas vert."
	default:
		return "Bot local (Ollama non joignable). Essaie /help."
	}
}

// isDiagQuery reports the connection diagnostic command.
// A free-text question, even one that asks why, stays a question for the assistant.
func isDiagQuery(msg string) bool {
	return strings.ToLower(strings.TrimSpace(msg)) == "/diag"
}

// localDiag adds the latency this client can measure and the links it holds.
// commandRTT is the round trip of this /diag call. Zero means the server did not answer.
func (c *Client) localDiag(commandRTT time.Duration) string {
	c.mu.RLock()
	probe := c.serverLatency
	direct, relay := 0, 0
	for range c.conns {
		direct++
	}
	for communityID, peers := range c.relayMode {
		for id, on := range peers {
			if on && (c.conns[id] == nil || c.linkCommunity[id] != communityID) {
				relay++
			}
		}
	}
	c.mu.RUnlock()
	commandLatency := "serveur injoignable"
	if commandRTT > 0 {
		commandLatency = fmt.Sprintf("%d ms", commandRTT.Milliseconds())
	}
	probeLatency := "inconnue"
	if probe > 0 {
		probeLatency = fmt.Sprintf("%d ms", probe.Milliseconds())
	}
	return markdown.Table([]string{"Indicateur", "Valeur"}, [][]string{
		{"Latence de la commande", commandLatency},
		{"Latence du dernier contrôle serveur", probeLatency},
		{"Liaisons", fmt.Sprintf("%d directe(s), %d en relais", direct, relay)},
	})
}

// claimTarget reports whether msg is /claim, and the community name typed after it.
func claimTarget(msg string) (name string, isClaim bool) {
	trimmed := strings.TrimSpace(msg)
	lower := strings.ToLower(trimmed)
	if lower == "/claim" {
		return "", true
	}
	if strings.HasPrefix(lower, "/claim ") {
		return strings.TrimSpace(trimmed[len("/claim"):]), true
	}
	return "", false
}
