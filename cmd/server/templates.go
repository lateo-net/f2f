package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"f2f/internal/templates"
	"golang.org/x/time/rate"
)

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
	data, err := io.ReadAll(io.LimitReader(r.Body, 8<<20)) // max 8 MiB
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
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

// ensureBuiltinTemplates stores light and dark so every server offers them.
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
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"templates": templates.Merge(list),
			"history":   history,
			"reported":  reported,
		})
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, int64(templates.MaxTemplateSize)+8192)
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
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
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
		id := templates.ID(req.Name, cleanHTML)
		// A signature names the peer who uploaded this page. A missing signature
		// still saves the theme, with no user. A bad one is refused before the save,
		// so a label in author cannot be stored as that user.
		uploader, ok := s.signedTemplateUploader(w, r, id, req.PeerID, req.Signature, req.PublicKey, req.Timestamp)
		if !ok {
			return
		}
		// The same id means the same name and the same page, so this save is an
		// update. A new id is an add. The check happens before the row is written.
		op := "add"
		existed, err := s.store.TemplateExists(id)
		if err != nil {
			log.Printf("template exists %s: %v", id, err)
		} else if existed {
			op = "update"
		}
		if err := s.store.SaveTemplate(id, req.Name, cleanHTML, cleanCSS, req.Author, req.PreferredLang); err != nil {
			http.Error(w, "save failed", http.StatusInternalServerError)
			return
		}
		// The first signed peer stays. A later upload does not replace that user.
		if uploader != "" {
			if err := s.store.NoteTemplateUploader(id, uploader); err != nil {
				log.Printf("template uploader %s: %v", id, err)
			}
		}
		// The menu keeps one row. The history tooltip still needs this upload.
		if err := s.store.NoteTemplateUpload(req.Name, id, op, time.Now().Unix()); err != nil {
			log.Printf("template history %s: %v", req.Name, err)
		}
		// The id can stay the same while the picture changes, so the swatch
		// is rebuilt now. A failure leaves the theme saved; the daily pass retries.
		s.refreshTemplatePreview(id)
		s.forgetThemeCatalog()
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
// An id is deleted only when a newer row already has that name. light and dark
// are never part of that set. Each kept row is stored under the capitalized label.
func (s *Server) handleTemplateDrop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.allowTemplateDrop(clientIP(r)) {
		http.Error(w, "slow down", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req struct {
		Drop []string `json:"drop"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Drop) == 0 || len(req.Drop) > 32 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	list, err := s.store.ListTemplates()
	if err != nil {
		http.Error(w, "db error", http.StatusInternalServerError)
		return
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
		if err := s.store.DeleteTemplate(id); err != nil {
			continue
		}
		deleted = append(deleted, id)
	}
	for _, row := range shown {
		id, name := row["id"], row["name"]
		if !templateDropID(id) || name == "" {
			continue
		}
		if err := s.store.RenameTemplate(id, name); err != nil {
			log.Printf("template rename %s: %v", id, err)
		}
	}
	s.forgetThemeCatalog()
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
	name, html, css, lang, err := s.store.GetTemplate(id)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	log.Printf("template %s downloaded by %s", id, clientIP(r))
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"id": id, "name": name, "html": html, "css": css, "preferred_lang": lang,
	})
}
