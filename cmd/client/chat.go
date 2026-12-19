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
)

// handleMessage routes one decrypted peer frame.
func (c *Client) handleMessage(from, communityID string, raw []byte) {
	if id, ok := isDeliveryAck(raw); ok {
		c.acknowledgeChatDelivery(from, id)
		return
	}
	if id, payload, ok := deliveryPayload(raw); ok {
		c.acceptChatDelivery(from, communityID, id, payload)
		return
	}
	c.mu.RLock()
	if c.muted[from] {
		c.mu.RUnlock()
		return
	}
	c.mu.RUnlock()
	// Fast path: binary data chunk
	if name, offset, data, eof, ok := files.DecodeBinaryData(raw); ok {
		c.handleBinaryData(from, name, offset, data, eof)
		return
	}
	typ, payload, err := files.Decode(raw)
	if err != nil {
		// fallback to plain chat
		c.handleChat(from, communityID, raw)
		return
	}
	switch typ {
	case "CHAT", "PM":
		c.handleChat(from, communityID, raw)
	case "PROFILE":
		c.handleProfile(from, payload)
	case "WALL":
		c.handleWall(from, communityID, raw)
	case "SEARCH":
		c.handleSearch(from, communityID, payload)
	case "SEARCH_RESP":
		c.handleSearchResp(from, communityID, payload)
	case "GET":
		c.handleGet(from, communityID, payload)
	default:
		log.Printf("unknown msg type %s from %s", typ, from[:8])
	}
}

// handleChat stores an incoming room message or private message.
// Private messages are kept per peer so the private-chat tab can show one thread.
func (c *Client) handleChat(from, communityID string, raw []byte) {
	text := string(raw)
	pm := false
	if len(text) > 3 && text[:3] == "PM " {
		pm = true
		text = text[3:]
	} else if len(text) > 5 && text[:5] == "CHAT " {
		text = text[5:]
	}
	text = c.maskChat(communityID, imageutil.SanitizeMessage(text))
	if strings.TrimSpace(text) == "" {
		return
	}
	c.mu.Lock()
	if pm {
		if c.pm == nil {
			c.pm = map[string][]ChatMsg{}
		}
		c.pm[from] = append(c.pm[from], ChatMsg{
			From: from,
			Peer: from,
			Text: text,
			TS:   time.Now().Unix(),
			PM:   true,
		})
		if len(c.pm[from]) > 200 {
			c.pm[from] = c.pm[from][len(c.pm[from])-200:]
		}
		c.mu.Unlock()
		log.Printf("pm from %s [%s]: %s", from[:8], communityID[:8], briefText(text))
		return
	}
	c.chat[communityID] = append(c.chat[communityID], ChatMsg{
		From: from,
		Text: text,
		TS:   time.Now().Unix(),
		PM:   false,
	})
	// keep last 200 messages for live chat
	if len(c.chat[communityID]) > 200 {
		c.chat[communityID] = c.chat[communityID][len(c.chat[communityID])-200:]
	}
	c.mu.Unlock()
	log.Printf("live from %s [%s]: %s", from[:8], communityID[:8], briefText(text))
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
func (c *Client) broadcastChat(communityID, text string) error {
	text = c.maskChat(communityID, imageutil.SanitizeMessage(text))
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("message vide")
	}
	wire := "CHAT " + text
	c.mu.RLock()
	peers := make(map[string]bool, len(c.peers[communityID])+len(c.conns))
	for _, peer := range c.peers[communityID] {
		peers[peer.PeerID] = true
	}
	c.mu.RUnlock()
	recipients := make([]string, 0, len(peers))
	for peer := range peers {
		recipients = append(recipients, peer)
	}
	id, err := c.queueChatDeliveries(communityID, wire, recipients)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.chat[communityID] = append(c.chat[communityID], ChatMsg{
		From:           c.identity.ID,
		Text:           text,
		TS:             time.Now().Unix(),
		PM:             false,
		DeliveryID:     id,
		DeliveryStatus: deliveryStatus(id),
	})
	if len(c.chat[communityID]) > 200 {
		c.chat[communityID] = c.chat[communityID][len(c.chat[communityID])-200:]
	}
	c.mu.Unlock()
	for _, peer := range recipients {
		c.sendPendingChatToPeer(peer)
	}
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
	wire := []byte("PM " + text)
	c.mu.RLock()
	cid := communityID
	secret := ""
	for _, comm := range c.config.Communities {
		if comm.ID == cid {
			secret = comm.Secret
			break
		}
	}
	c.mu.RUnlock()
	if cid == "" || secret == "" {
		return fmt.Errorf("community is unavailable for queued private message")
	}
	id, err := c.queueChatDeliveries(cid, string(wire), []string{peerID})
	if err != nil {
		return err
	}
	c.appendPM(peerID, c.identity.ID, text, id)
	c.sendPendingChatToPeer(peerID)
	return nil
}

// appendPM stores one private message in the thread with peerID.
// from is the author: the local peer, the remote peer, or "bot"; deliveryID is optional for queued sends.
func (c *Client) appendPM(peerID, from, text string, deliveryID ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pm == nil {
		c.pm = map[string][]ChatMsg{}
	}
	msg := ChatMsg{
		From: from,
		Peer: peerID,
		Text: text,
		TS:   time.Now().Unix(),
		PM:   true,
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

// clearBotChat drops the private thread with the assistant.
// Other private threads, the room, and the wall stay. The messages were only in memory.
func (c *Client) clearBotChat() {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.pm, "bot")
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
	case "mute", "unmute", "silence", "kick", "ban", "unban", "transfer":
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
	if action == "transfer" {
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
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || strings.TrimSpace(req.Text) == "" {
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
	if clearCommand(req.Message) {
		c.clearBotChat()
		c.mu.RLock()
		server := c.config.ServerURL
		lang := c.config.Language
		var cid string
		if comm, ok := c.communityByIDOrName(req.Community); ok {
			cid = comm.ID
		}
		// An empty or unknown community still talks to the first joined one.
		if cid == "" && len(c.config.Communities) > 0 {
			cid = c.config.Communities[0].ID
		}
		c.mu.RUnlock()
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
	var cid, commName, lang string
	c.mu.RLock()
	lang = c.config.Language
	if comm, ok := c.communityByIDOrName(req.Community); ok {
		cid = comm.ID
		commName = comm.Name
	}
	// An empty or unknown community still talks to the first joined one.
	if cid == "" && len(c.config.Communities) > 0 {
		cid = c.config.Communities[0].ID
		commName = c.config.Communities[0].Name
	}
	server := c.config.ServerURL
	c.mu.RUnlock()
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
			if req.Profile == "expert" {
				if streaming {
					_ = writeStreamEvent(map[string]any{"error": err.Error()})
					return
				}
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			reply = c.localBot(lang, req.Message)
			commandRTT = 0
		} else {
			reply = got
		}
	}
	if isDiagQuery(req.Message) {
		reply = strings.TrimRight(reply, "\n") + "\n" + c.localDiag(commandRTT)
	}
	reply = c.maskChat(cid, reply)
	c.appendPM("bot", c.identity.ID, req.Message)
	c.appendPM("bot", "bot", reply)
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
		return "Le serveur est injoignable : l'état et la mémoire des index ne peuvent pas être lus. Réessaie quand le bandeau est vert."
	case guides.InfoAPICommand(msg):
		// The protocol table is compiled into the client, so this reading
		// does not need the server. The other /info commands do.
		return guides.InfoAPIReply(msg)
	case lower == "/info" || strings.HasPrefix(lower, "/info "):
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
	seen := map[string]bool{}
	for id := range c.conns {
		if c.relayMode[id] {
			relay++
		} else {
			direct++
		}
		seen[id] = true
	}
	for id, on := range c.relayMode {
		if on && !seen[id] {
			relay++
		}
	}
	c.mu.RUnlock()
	var b strings.Builder
	if commandRTT > 0 {
		fmt.Fprintf(&b, "Latence de la commande : %d ms.\n", commandRTT.Milliseconds())
	} else {
		b.WriteString("Latence de la commande : serveur injoignable.\n")
	}
	if probe > 0 {
		fmt.Fprintf(&b, "Latence du dernier contrôle serveur : %d ms.\n", probe.Milliseconds())
	} else {
		b.WriteString("Latence du dernier contrôle serveur : inconnue.\n")
	}
	fmt.Fprintf(&b, "Liaisons : %d directe(s), %d en relais.", direct, relay)
	return b.String()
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
