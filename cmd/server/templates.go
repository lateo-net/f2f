//go:build linux

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/templates"
	"golang.org/x/time/rate"
)

const (
	// templateWriteInterval is the sustained budget for public template writes.
	// It keeps anonymous clients from turning image validation and storage into
	// an unbounded request loop without changing any existing limiter constant.
	templateWriteInterval = time.Second
	// templateWriteBurst covers the five pictures and one archive in a normal
	// template upload, plus a small retry margin.
	templateWriteBurst = 8
	// maxUploadedThemes caps the catalog of uploaded themes. Built-in
	// appearances are stored too and do not count against this cap. A re-upload of an
	// existing id is still accepted when the catalog is full.
	maxUploadedThemes = 256
)

// allowTemplateWrite limits template archive uploads and image checks by
// source address. The check is made before reading either request body.
func (s *Server) allowTemplateWrite(ip string) bool {
	return s.allowLimiter(&s.templateWriteLimiter, ip, rate.Every(templateWriteInterval), templateWriteBurst)
}

// isSafeImage reports a JPEG or PNG the image check may accept.
func isSafeImage(data []byte) bool {
	if len(data) < 12 {
		return false
	}
	// PNG
	if bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return true
	}
	// JPEG
	if bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}) {
		return true
	}
	// GIF
	if bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")) {
		return true
	}
	// WebP
	if bytes.HasPrefix(data, []byte("RIFF")) && bytes.Contains(data[:12], []byte("WEBP")) {
		return true
	}
	return false
}

// handleImageCheck accepts or refuses one uploaded picture.
func (s *Server) handleImageCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.allowTemplateWrite(clientIP(r)) {
		http.Error(w, "slow down", http.StatusTooManyRequests)
		return
	}
	const maxImageCheckBytes = 8 << 20
	data, err := io.ReadAll(io.LimitReader(r.Body, maxImageCheckBytes+1))
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
		return
	}
	if len(data) > maxImageCheckBytes {
		http.Error(w, "image too large", http.StatusRequestEntityTooLarge)
		return
	}
	if !isSafeImage(data) {
		http.Error(w, "not a safe image", http.StatusBadRequest)
		return
	}
	// return a short hash as proof of validation
	h := sha256.Sum256(data)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"status": "ok",
		"hash":   fmt.Sprintf("%x", h[:8]),
	})
}

// ensureBuiltinTemplates stores the shipped appearances so every server offers them.
func (s *Server) ensureBuiltinTemplates() {
	for _, t := range templates.Builtins() {
		if err := s.store.SaveTemplate(t.ID, t.Name, "", t.CSS, "f2f", ""); err != nil {
			log.Printf("builtin template %s: %v", t.ID, err)
		}
	}
}

// handleTemplates lists themes or stores one uploaded archive.
func (s *Server) handleTemplates(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		themeModerator, signed, ok := s.themeRoleFromList(w, r)
		if !ok {
			return
		}
		list, err := s.store.ListTemplates()
		if err != nil {
			http.Error(w, "db error", http.StatusInternalServerError)
			return
		}
		history, err := s.store.ListTemplateHistory()
		if err != nil {
			log.Printf("template history: %v", err)
			history = map[string][]templates.Upload{}
		}
		if history == nil {
			history = map[string][]templates.Upload{}
		}
		reported, err := s.store.ListReportedTemplateIDs()
		if err != nil {
			log.Printf("template reports: %v", err)
			reported = []string{}
		}
		if reported == nil {
			reported = []string{}
		}
		out := map[string]any{
			"templates": templates.Merge(list),
			"history":   history,
			"reported":  reported,
		}
		// A signed list tells this peer whether the administrator named them.
		// An anonymous list stays public and does not include that flag.
		if signed {
			out["theme_moderator"] = themeModerator
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(out)
	case http.MethodPost:
		if !s.allowTemplateWrite(clientIP(r)) {
			http.Error(w, "slow down", http.StatusTooManyRequests)
			return
		}
		var req struct {
			Name          string `json:"name"`
			HTML          string `json:"html"`
			CSS           string `json:"css"`
			Author        string `json:"author"`
			PreferredLang string `json:"preferred_lang"`
			PeerID        string `json:"peer_id"`
			Timestamp     int64  `json:"timestamp"`
			Signature     string `json:"signature"`
			PublicKey     string `json:"public_key"`
		}
		if err := decodeCappedJSON(r, int64(templates.MaxTemplateSize)+8192, &req); err != nil || req.Name == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		cleanHTML, cleanCSS, err := templates.Sanitize(req.HTML, req.CSS)
		if err != nil {
			http.Error(w, "rejected: "+err.Error(), http.StatusBadRequest)
			return
		}
		// The id follows the capitalized name, so a later upload of the same
		// page under "asimov" or "Asimov" updates one row.
		req.Name = templates.CapitalizeName(req.Name)
		if req.Name == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if templates.ReservedName(req.Name) {
			http.Error(w, "nom réservé", http.StatusBadRequest)
			return
		}
		id := templates.ID(req.Name, cleanHTML)
		// A signature names the peer who uploaded this page. An unsigned upload
		// is refused, so a label in author cannot be stored as that user.
		uploader, ok := s.signedTemplateUploader(w, r, id, req.PeerID, req.Signature, req.PublicKey, req.Timestamp)
		if !ok {
			return
		}
		if !s.themeCatalogHasRoom(w, id) {
			return
		}
		// The row, uploader, preview invalidation, and history entry are one
		// transaction. The operation is determined inside it, so concurrent
		// first uploads cannot both be recorded as adds.
		op, err := s.store.SaveTemplateUpload(id, req.Name, cleanHTML, cleanCSS, req.Author, req.PreferredLang, uploader, time.Now().Unix())
		if err != nil {
			http.Error(w, "save failed", http.StatusInternalServerError)
			return
		}
		// The id can stay the same while the picture changes, so the swatch
		// is rebuilt now. A failure leaves the theme saved; the daily pass retries.
		s.refreshTemplatePreview(id)
		// The next info or presence reply carries this revision, which is how
		// connected clients learn that a theme was added or saved again.
		log.Printf("template %s %s, revision %s", id, op, s.themeCatalogRev())
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"id": id, "status": "saved"})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// allowTemplateDrop limits duplicate cleanup to a few calls per address.
// The menu asks once when it sees an older copy. A burst covers two clients
// opening the page together.
func (s *Server) allowTemplateDrop(ip string) bool {
	return s.allowLimiter(&s.templateDropLimiter, ip, rate.Every(10*time.Second), 3)
}

// templateDropID accepts the ids this server stores: a short hex hash, or a
// built-in name made of letters. Anything else is ignored.
func templateDropID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		default:
			return false
		}
	}
	return true
}

// handleTemplateDrop removes older copies of one capitalized theme name.
// An id is deleted only when a newer row already has that name, or when that
// name is reserved for a shipped appearance. Built-in ids are never part of
// that set. Each kept row is stored under the capitalized label.
func (s *Server) handleTemplateDrop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.allowTemplateDrop(clientIP(r)) {
		http.Error(w, "slow down", http.StatusTooManyRequests)
		return
	}
	var req struct {
		Drop      []string `json:"drop"`
		PeerID    string   `json:"peer_id"`
		Timestamp int64    `json:"timestamp"`
		Signature string   `json:"signature"`
		PublicKey string   `json:"public_key"`
	}
	if err := decodeCappedJSON(r, 8<<10, &req); err != nil || len(req.Drop) == 0 || len(req.Drop) > 32 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	// Duplicate cleanup is not an anonymous upload. The signature covers the
	// exact ordered ID list, so a captured request cannot be repurposed for
	// another set of deletions. Theme uploads require the same kind of signature.
	pub, sig, keyOK := parsePeerKey(req.PublicKey, req.Signature)
	payload := "template-drop|" + strings.Join(req.Drop, ",")
	if !keyOK || !signedPeer(pub, protocol.TemplateScope, req.PeerID, req.Timestamp, []byte(payload), sig) {
		s.rejectSig(w, r, protocol.TemplateScope)
		return
	}
	list, err := s.store.ListTemplates()
	if err != nil {
		http.Error(w, "db error", http.StatusInternalServerError)
		return
	}
	versions := make(map[string]int64, len(list))
	for _, row := range list {
		version, parseErr := strconv.ParseInt(row["version"], 10, 64)
		if parseErr == nil {
			versions[row["id"]] = version
		}
	}
	shown, replace := templates.Collapse(list)
	var deleted []string
	for _, id := range req.Drop {
		if !templateDropID(id) {
			continue
		}
		if _, ok := replace[id]; !ok {
			continue
		}
		expected, ok := versions[id]
		if !ok {
			continue
		}
		removed, err := s.store.DeleteTemplateIfVersion(id, expected)
		if err != nil {
			continue
		}
		if removed {
			deleted = append(deleted, id)
		}
	}
	for _, row := range shown {
		id, name := row["id"], row["name"]
		if !templateDropID(id) || name == "" {
			continue
		}
		expected, ok := versions[id]
		if !ok {
			continue
		}
		if err := s.store.RenameTemplateIfVersion(id, name, expected); err != nil {
			log.Printf("template rename %s: %v", id, err)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"deleted": deleted})
}

// handleTemplateGet returns one theme page and stylesheet.
func (s *Server) handleTemplateGet(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		http.Error(w, "missing id", http.StatusBadRequest)
		return
	}
	if b, ok := templates.Lookup(id); ok {
		log.Printf("template %s downloaded by %s", id, clientIP(r))
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"id": id, "name": b.Name, "html": "", "css": b.CSS, "preferred_lang": "",
		})
		return
	}
	name, html, css, lang, createdAt, version, err := s.store.GetTemplateVersioned(id)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	log.Printf("template %s downloaded by %s", id, clientIP(r))
	w.Header().Set("Content-Type", "application/json")
	reply := map[string]string{
		"id": id, "name": name, "html": html, "css": css, "preferred_lang": lang,
		"version": strconv.FormatInt(version, 10),
	}
	if createdAt > 0 {
		reply["created_at"] = strconv.FormatInt(createdAt, 10)
	}
	json.NewEncoder(w).Encode(reply)
}
