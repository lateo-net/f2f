//go:build linux

package main

import (
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/storage"
	"f2f/internal/templates"
	"golang.org/x/time/rate"
)

// allowTemplateReport limits report, ignore, and removal calls from one address.
// A member reports one theme at a time. The burst covers a short retry.
func (s *Server) allowTemplateReport(ip string) bool {
	return s.allowLimiter(&s.templateReportLimiter, ip, rate.Every(10*time.Second), 3)
}

// templateActor is the peer who signed a theme request.
type templateActor struct {
	ID     string
	PeerID string
}

// themeBody is one signed theme request after the JSON is read.
// The signature is checked by the caller, because the payload depends on the route.
type themeBody struct {
	actor templateActor
	ts    int64
	sig   []byte
	pub   ed25519.PublicKey
}

// readThemeBody checks the method, the rate limit, and that the peer id is the key.
// The signature itself is checked afterwards, once the route payload is known.
func (s *Server) readThemeBody(w http.ResponseWriter, r *http.Request) (themeBody, bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return themeBody{}, false
	}
	if s.store == nil {
		http.Error(w, "db error", http.StatusInternalServerError)
		return themeBody{}, false
	}
	if !s.allowTemplateReport(clientIP(r)) {
		http.Error(w, "slow down", http.StatusTooManyRequests)
		return themeBody{}, false
	}
	var req struct {
		ID        string `json:"id"`
		PeerID    string `json:"peer_id"`
		Timestamp int64  `json:"timestamp"`
		Signature string `json:"signature"`
		PublicKey string `json:"public_key"`
	}
	if err := decodeCappedJSON(r, 4<<10, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return themeBody{}, false
	}
	pubBytes, err := base64.StdEncoding.DecodeString(req.PublicKey)
	pub := ed25519.PublicKey(pubBytes)
	sig, sigErr := base64.StdEncoding.DecodeString(req.Signature)
	if err != nil || sigErr != nil || !validPeerID(req.PeerID) || !samePeer(pub, req.PeerID) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return themeBody{}, false
	}
	return themeBody{
		actor: templateActor{ID: req.ID, PeerID: req.PeerID},
		ts:    req.Timestamp,
		sig:   sig,
		pub:   pub,
	}, true
}

// themeSignatureOK checks the signature over payload and answers 401 when it fails.
// payload includes the theme id for a report, an ignore, or a removal, so a
// signed list request cannot be replayed as a deletion.
func (s *Server) themeSignatureOK(w http.ResponseWriter, r *http.Request, raw themeBody, payload string) bool {
	if !protocol.Verify(raw.pub, protocol.TemplateScope, raw.actor.PeerID, raw.ts, []byte(payload), raw.sig) {
		s.rejectSig(w, r, protocol.TemplateScope)
		return false
	}
	return true
}

// signedTemplateUploader checks the required signature on a theme upload.
// The signature covers template-upload|id. A missing or bad signature is
// refused here, and the caller must not save the theme. The returned peer
// is the signer. The free-text author label is not this user.
func (s *Server) signedTemplateUploader(w http.ResponseWriter, r *http.Request, id, peerID, signature, publicKey string, ts int64) (string, bool) {
	pubBytes, err := base64.StdEncoding.DecodeString(publicKey)
	pub := ed25519.PublicKey(pubBytes)
	sig, sigErr := base64.StdEncoding.DecodeString(signature)
	if err != nil || sigErr != nil || !validPeerID(peerID) ||
		!signedPeer(pub, protocol.TemplateScope, peerID, ts, []byte(protocol.TemplateUploadPayload(id)), sig) {
		s.rejectSig(w, r, protocol.TemplateScope)
		return "", false
	}
	return peerID, true
}

// themeModeratorSet keeps the configured peer ids that may moderate themes.
// An empty or invalid list means no peer can ignore or remove a theme.
func themeModeratorSet(ids []string) map[string]bool {
	out := map[string]bool{}
	for _, id := range ids {
		id = strings.ToLower(strings.TrimSpace(id))
		if validPeerID(id) {
			out[id] = true
		}
	}
	return out
}

// themeRoleFromList reads an optional signature on GET /v1/templates.
// No signature leaves the public list unsigned. A partial or bad signature
// is refused. A valid signature reports whether this peer is a theme moderator.
func (s *Server) themeRoleFromList(w http.ResponseWriter, r *http.Request) (moderator, signed, ok bool) {
	q := r.URL.Query()
	peerID := q.Get("peer_id")
	tsRaw := q.Get("timestamp")
	sigRaw := q.Get("signature")
	pubRaw := q.Get("public_key")
	if peerID == "" && tsRaw == "" && sigRaw == "" && pubRaw == "" {
		return false, false, true
	}
	ts, err := strconv.ParseInt(tsRaw, 10, 64)
	pub, sig, keyOK := parsePeerKey(pubRaw, sigRaw)
	if err != nil || !keyOK || !validPeerID(peerID) ||
		!signedPeer(pub, protocol.TemplateScope, peerID, ts, []byte(protocol.TemplateRolePayload()), sig) {
		s.rejectSig(w, r, protocol.TemplateScope)
		return false, false, false
	}
	return s.peerModerates(peerID), true, true
}

// peerModerates reports whether this peer is listed as a theme moderator.
// Theme removal and ignoring are global. Creating a community is not enough:
// any member can create one, so that role would let a stranger delete themes.
func (s *Server) peerModerates(peerID string) bool {
	if !validPeerID(peerID) {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.themeModerators[peerID]
}

// themeCatalogHasRoom refuses a new uploaded theme when the catalog is full.
// A re-upload of an id already stored is allowed. Built-in appearances
// do not count. The caller has already sanitized the upload.
func (s *Server) themeCatalogHasRoom(w http.ResponseWriter, id string) bool {
	if s.store == nil {
		http.Error(w, "db error", http.StatusInternalServerError)
		return false
	}
	exists, err := s.store.TemplateExists(id)
	if err != nil {
		http.Error(w, "db error", http.StatusInternalServerError)
		return false
	}
	if exists {
		return true
	}
	list, err := s.store.ListTemplates()
	if err != nil {
		http.Error(w, "db error", http.StatusInternalServerError)
		return false
	}
	n := 0
	for _, row := range list {
		if templates.IsBuiltin(row["id"]) {
			continue
		}
		n++
	}
	if n >= maxUploadedThemes {
		http.Error(w, "theme catalog full", http.StatusRequestEntityTooLarge)
		return false
	}
	return true
}

// handleTemplateReport stores one member's report of an uploaded theme.
// Shipped appearances are refused. An unknown id is refused. Nothing is deleted:
// deletion is a separate moderator request, and only after a report exists.
func (s *Server) handleTemplateReport(w http.ResponseWriter, r *http.Request) {
	raw, ok := s.readThemeBody(w, r)
	if !ok {
		return
	}
	if !templates.ValidTemplateID(raw.actor.ID) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !s.themeSignatureOK(w, r, raw, protocol.TemplateReportPayload(raw.actor.ID)) {
		return
	}
	exists, err := s.store.TemplateExists(raw.actor.ID)
	if err != nil {
		http.Error(w, "db error", http.StatusInternalServerError)
		return
	}
	if !exists {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err := s.store.NoteTemplateReport(raw.actor.ID, raw.actor.PeerID, time.Now().Unix()); err != nil {
		log.Printf("template report %s: %v", raw.actor.ID, err)
		http.Error(w, "db error", http.StatusInternalServerError)
		return
	}
	log.Printf("template report %s by %s", raw.actor.ID, shortID(raw.actor.PeerID))
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "saved"})
}

// handleTemplateReports returns report lines to a moderator.
// Another member receives 403. Each line is the theme id, its name, the
// reporter, the peer who signed the upload, and the time the server stored
// the report. The author label and the stylesheet are not sent.
func (s *Server) handleTemplateReports(w http.ResponseWriter, r *http.Request) {
	raw, ok := s.readThemeBody(w, r)
	if !ok {
		return
	}
	if !s.themeSignatureOK(w, r, raw, protocol.TemplateReportsPayload()) {
		return
	}
	if !s.peerModerates(raw.actor.PeerID) {
		http.Error(w, "not moderator", http.StatusForbidden)
		return
	}
	rows, err := s.store.ListTemplateReports()
	if err != nil {
		log.Printf("template reports: %v", err)
		http.Error(w, "db error", http.StatusInternalServerError)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if !templates.ValidTemplateID(row.ID) || !validPeerID(row.Peer) {
			continue
		}
		name := templates.CapitalizeName(row.Name)
		if name == "" {
			name = row.ID
		}
		uploader := ""
		if validPeerID(row.Uploader) {
			uploader = row.Uploader
		}
		out = append(out, map[string]any{
			"id":       row.ID,
			"name":     name,
			"peer":     row.Peer,
			"uploader": uploader,
			"at":       row.At,
		})
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"reports": out})
}

// handleTemplateIgnore drops the reports of one uploaded theme.
// The theme and its history stay. A moderator may ask again after a new report.
// Shipped appearances are refused. An unknown id is a missing theme.
func (s *Server) handleTemplateIgnore(w http.ResponseWriter, r *http.Request) {
	raw, ok := s.readThemeBody(w, r)
	if !ok {
		return
	}
	if !templates.ValidTemplateID(raw.actor.ID) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !s.themeSignatureOK(w, r, raw, protocol.TemplateIgnorePayload(raw.actor.ID)) {
		return
	}
	if !s.peerModerates(raw.actor.PeerID) {
		http.Error(w, "not moderator", http.StatusForbidden)
		return
	}
	err := s.store.ClearTemplateReports(raw.actor.ID)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("template ignore %s: %v", raw.actor.ID, err)
		http.Error(w, "db error", http.StatusInternalServerError)
		return
	}
	log.Printf("template reports cleared %s by %s", raw.actor.ID, shortID(raw.actor.PeerID))
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ignored"})
}

// handleTemplateRemove deletes one uploaded theme when a moderator asks
// and that theme has been reported. Shipped appearances and a theme with no report stay.
func (s *Server) handleTemplateRemove(w http.ResponseWriter, r *http.Request) {
	raw, ok := s.readThemeBody(w, r)
	if !ok {
		return
	}
	if !templates.ValidTemplateID(raw.actor.ID) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !s.themeSignatureOK(w, r, raw, protocol.TemplateRemovePayload(raw.actor.ID)) {
		return
	}
	if !s.peerModerates(raw.actor.PeerID) {
		http.Error(w, "not moderator", http.StatusForbidden)
		return
	}
	err := s.store.RemoveReportedTemplate(raw.actor.ID)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if errors.Is(err, storage.ErrTemplateNotReported) {
		http.Error(w, "not reported", http.StatusForbidden)
		return
	}
	if err != nil {
		log.Printf("template remove %s: %v", raw.actor.ID, err)
		http.Error(w, "db error", http.StatusInternalServerError)
		return
	}
	log.Printf("template removed %s by %s", raw.actor.ID, shortID(raw.actor.PeerID))
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "deleted"})
}
