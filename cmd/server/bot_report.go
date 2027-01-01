//go:build linux

package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"time"

	"f2f/internal/protocol"
)

const (
	// botIdentitySetting is the SQLite key of the bot's Ed25519 private key.
	// The value is base64. It is never logged and never sent to a client.
	botIdentitySetting = "bot_identity"
	// botTicketBytes is the random ticket length. 16 bytes is 32 hex characters.
	botTicketBytes = 16
	// botTicketTTL is how long a warn verdict may still open a bot report.
	// The wall review can take a couple of minutes, and the post follows it.
	botTicketTTL = 512 * time.Second
	// botTicketCap bounds outstanding tickets so a flood of warn verdicts
	// cannot grow the map without limit. Expired tickets are dropped first.
	botTicketCap = 256
	// botReportBodyCap is the largest bot-report request. The ciphertext is
	// one timestamp, far below a wall message.
	botReportBodyCap = 16 << 10
)

// botTicket is one unused warn verdict. Only the member who received it,
// in that community, may spend it, and only before Expires.
type botTicket struct {
	Community string
	Peer      string
	Expires   time.Time
}

// ensureBotIdentity loads the bot key, or creates it once and stores it.
// A corrupt stored key is left untouched: replacing it would orphan reports
// already signed under the previous identity. The private key stays in memory.
func (s *Server) ensureBotIdentity() *protocol.PeerIdentity {
	if s == nil {
		return nil
	}
	s.botMu.Lock()
	defer s.botMu.Unlock()
	return s.ensureBotIdentityLocked()
}

// ensureBotIdentityLocked is ensureBotIdentity with botMu held.
func (s *Server) ensureBotIdentityLocked() *protocol.PeerIdentity {
	if s.botID != nil {
		return s.botID
	}
	if s.store == nil {
		return nil
	}
	stored, err := s.store.GetSettingE(botIdentitySetting, "")
	if err != nil {
		log.Printf("bot identity: %v", err)
		return nil
	}
	if stored != "" {
		raw, err := base64.StdEncoding.DecodeString(stored)
		if err != nil {
			log.Printf("bot identity: stored key unreadable")
			return nil
		}
		id, err := protocol.IdentityFromPrivate(raw)
		if err != nil {
			log.Printf("bot identity: stored key unreadable")
			return nil
		}
		s.botID = id
		return id
	}
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		log.Printf("bot identity: %v", err)
		return nil
	}
	encoded := base64.StdEncoding.EncodeToString(id.PrivateKey)
	if err := s.store.SetSetting(botIdentitySetting, encoded); err != nil {
		log.Printf("bot identity: %v", err)
		return nil
	}
	s.botID = id
	log.Printf("[config] bot identity %s", shortID(id.ID))
	return id
}

// botPeerID is the public identifier clients use to show the bot's name and avatar.
// An empty string means the identity is not available.
func (s *Server) botPeerID() string {
	id := s.ensureBotIdentity()
	if id == nil {
		return ""
	}
	return id.ID
}

// issueBotTicket records one warn verdict and returns the ticket the client
// must present to append the bot report. An empty result means no report
// can be filed: the post itself is already allowed to proceed.
func (s *Server) issueBotTicket(communityID, peerID string) string {
	if communityID == "" || peerID == "" || s.ensureBotIdentity() == nil {
		return ""
	}
	var raw [botTicketBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		log.Printf("bot ticket: %v", err)
		return ""
	}
	ticket := hex.EncodeToString(raw[:])
	now := time.Now()
	s.botMu.Lock()
	defer s.botMu.Unlock()
	if s.botTickets == nil {
		s.botTickets = map[string]botTicket{}
	}
	s.dropExpiredBotTicketsLocked(now)
	if len(s.botTickets) >= botTicketCap {
		log.Printf("bot ticket: outstanding cap reached")
		return ""
	}
	s.botTickets[ticket] = botTicket{Community: communityID, Peer: peerID, Expires: now.Add(botTicketTTL)}
	return ticket
}

// dropExpiredBotTicketsLocked removes tickets whose lifetime has ended.
// The caller holds botMu.
func (s *Server) dropExpiredBotTicketsLocked(now time.Time) {
	for key, ticket := range s.botTickets {
		if !ticket.Expires.After(now) {
			delete(s.botTickets, key)
		}
	}
}

// takeBotTicket removes one ticket when it belongs to this member and community
// and has not expired. A missing, foreign, or stale ticket returns false.
// The ticket is removed before the append so two requests cannot both spend it.
// restoreBotTicket puts it back when the append did not store a record.
func (s *Server) takeBotTicket(ticket, communityID, peerID string) (botTicket, bool) {
	if ticket == "" {
		return botTicket{}, false
	}
	now := time.Now()
	s.botMu.Lock()
	defer s.botMu.Unlock()
	got, ok := s.botTickets[ticket]
	if !ok || got.Community != communityID || got.Peer != peerID || !got.Expires.After(now) {
		return botTicket{}, false
	}
	delete(s.botTickets, ticket)
	return got, true
}

// restoreBotTicket returns an unused ticket after a failed append, if it
// has not expired in the meantime.
func (s *Server) restoreBotTicket(ticket string, held botTicket) {
	if ticket == "" || !held.Expires.After(time.Now()) {
		return
	}
	s.botMu.Lock()
	defer s.botMu.Unlock()
	if s.botTickets == nil {
		s.botTickets = map[string]botTicket{}
	}
	if _, exists := s.botTickets[ticket]; exists {
		return
	}
	if len(s.botTickets) >= botTicketCap {
		return
	}
	s.botTickets[ticket] = held
}

// handleBotReport appends one wall report signed by the bot.
// The member who received the warn ticket supplies the ciphertext, because
// the server does not hold the community secret. The stored peer is the bot.
func (s *Server) handleBotReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.allowWrite(clientIP(r)) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	body, tooBig, err := readBody(r.Body, botReportBodyCap)
	if err != nil || tooBig {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	var req struct {
		CommunityID string `json:"community_id"`
		PeerID      string `json:"peer_id"`
		Prev        string `json:"prev"`
		Body        string `json:"body"`
		Ticket      string `json:"ticket"`
		Timestamp   int64  `json:"timestamp"`
		Signature   string `json:"signature"`
		PublicKey   string `json:"public_key"`
	}
	if json.Unmarshal(body, &req) != nil || req.CommunityID == "" || req.PeerID == "" || req.Ticket == "" || req.Body == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if len(req.CommunityID) < 8 || len(req.CommunityID) > 128 || len(req.Ticket) != botTicketBytes*2 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if req.Prev != "" && !hexHash(req.Prev) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	pub, sig, ok := parsePeerKey(req.PublicKey, req.Signature)
	if !ok {
		http.Error(w, "bad public key or signature", http.StatusBadRequest)
		return
	}
	if !s.checkAuthAllowed(w, r, req.CommunityID) {
		return
	}
	payload := protocol.BotReportPayload(req.Prev, req.Body, req.Ticket)
	if !signedPeer(pub, req.CommunityID, req.PeerID, req.Timestamp, payload, sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	bot := s.ensureBotIdentity()
	if bot == nil {
		http.Error(w, "bot identity unavailable", http.StatusServiceUnavailable)
		return
	}
	c := s.existingCommunity(req.CommunityID)
	if !s.admit(w, c, req.PeerID) {
		return
	}
	if !s.allowPeerWall(req.PeerID) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	if s.store == nil {
		http.Error(w, "wall unavailable", http.StatusInternalServerError)
		return
	}
	raw, err := base64.StdEncoding.DecodeString(req.Body)
	if err != nil || len(raw) == 0 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if len(raw) > s.wallRecordLimit() {
		http.Error(w, "wall too large", http.StatusRequestEntityTooLarge)
		return
	}
	held, ok := s.takeBotTicket(req.Ticket, req.CommunityID, req.PeerID)
	if !ok {
		http.Error(w, "bad ticket", http.StatusForbidden)
		return
	}
	// The bot is not a present member. Admission was checked for the member
	// who holds the ticket. The append itself is stored under the bot key.
	c.mu.Lock()
	if reason, status := s.admissionErrorLocked(c, req.PeerID, time.Now().Unix()); status != 0 {
		c.mu.Unlock()
		s.restoreBotTicket(req.Ticket, held)
		http.Error(w, reason, status)
		return
	}
	hash, tip, state, err := s.store.AppendWallRecord(req.CommunityID, bot.ID, req.Prev, "report", raw, s.wallCountLimit(), s.wallChainLimit())
	if err != nil {
		c.mu.Unlock()
		s.restoreBotTicket(req.Ticket, held)
		log.Printf("bot report %s: %v", shortID(req.CommunityID), err)
		http.Error(w, "wall not stored", http.StatusInternalServerError)
		return
	}
	if state == "ok" {
		c.wallRev++
	}
	c.mu.Unlock()
	switch state {
	case "conflict":
		s.restoreBotTicket(req.Ticket, held)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, "conflict\n"+tip)
	case "full":
		// The chain cannot accept the report. Spending the ticket again would
		// not help, and the warned post is already stored.
		http.Error(w, "wall full", http.StatusRequestEntityTooLarge)
	case "ok":
		s.clearFailures(clientIP(r), req.CommunityID)
		log.Printf("wall change received kind=report community=%s peer=%s", shortID(req.CommunityID), shortID(bot.ID))
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"hash": hash, "tip": tip})
	default:
		s.restoreBotTicket(req.Ticket, held)
		http.Error(w, "wall not stored", http.StatusInternalServerError)
	}
}
