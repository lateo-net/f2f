//go:build linux

package main

import (
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"time"

	"f2f/internal/storage"
	"f2f/internal/templates"
	"golang.org/x/time/rate"
)

// templatePreviewEvery is how often the server looks for themes with no swatch.
const templatePreviewEvery = 24 * time.Hour

// templatePreviewBatch is how many missing swatches one pass builds.
// The next day continues the rest, so one tick cannot decode every theme.
const templatePreviewBatch = 64

// previewLoop builds missing theme swatches once, then again every day.
// A theme uploaded later is built at that moment. This pass covers the ones
// that were stored before a swatch existed, or whose build failed.
func (s *Server) previewLoop() {
	s.ensureMissingPreviews()
	ticker := time.NewTicker(templatePreviewEvery)
	defer ticker.Stop()
	for range ticker.C {
		s.ensureMissingPreviews()
	}
}

// ensureMissingPreviews builds a swatch for each uploaded theme that has none.
// Shipped appearances are not included. A failure is logged with the short id only.
func (s *Server) ensureMissingPreviews() {
	if s == nil || s.store == nil {
		return
	}
	ids, err := s.store.TemplatesMissingPreview(templatePreviewBatch)
	if err != nil {
		log.Printf("template previews: %v", err)
		return
	}
	built := 0
	for _, id := range ids {
		if err := s.buildTemplatePreview(id); err != nil {
			log.Printf("template preview %s: %v", previewLogID(id), err)
			continue
		}
		built++
	}
	if built > 0 {
		log.Printf("template previews: built %d", built)
	}
}

// buildTemplatePreview reads one theme and stores its swatch.
// The stylesheet is not logged. Shipped appearances are refused. A missing theme
// returns sql.ErrNoRows and stores nothing.
func (s *Server) buildTemplatePreview(id string) error {
	if templates.IsBuiltin(id) || !templates.ValidTemplateID(id) {
		return sql.ErrNoRows
	}
	css, version, err := s.store.GetTemplatePreviewSource(id)
	if err != nil {
		return err
	}
	p := templates.BuildPreview(css)
	return s.store.SaveTemplatePreviewVersion(id, version, storage.TemplatePreview{
		Color: p.Color, Ink: p.Ink, Image: p.Image, Width: p.Width, Height: p.Height,
	})
}

// refreshTemplatePreview drops the stored swatch and builds it again.
// A save can change the picture while the id stays the same, so the old
// swatch would otherwise be kept until it was missing.
func (s *Server) refreshTemplatePreview(id string) {
	// Saving a template invalidates its old swatch in the same transaction.
	// Rebuilding without a separate delete avoids erasing a newer builder's
	// swatch; the version check makes an obsolete build a no-op.
	if err := s.buildTemplatePreview(id); err != nil {
		log.Printf("template preview %s: %v", previewLogID(id), err)
	}
}

// allowTemplatePreview limits swatch reads from one address.
// Opening the report list asks for a few themes. A tighter budget stops a
// loop from decoding every stylesheet through this route.
func (s *Server) allowTemplatePreview(ip string) bool {
	return s.allowLimiter(&s.templatePreviewLimiter, ip, rate.Every(2*time.Second), 8)
}

// handleTemplatePreview returns the stored swatch of one uploaded theme.
// A missing swatch is built on this request. Shipped appearances are refused.
// The answer is the colors, the JPEG, and its pixel size. The stylesheet is not sent.
func (s *Server) handleTemplatePreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	if s.store == nil {
		http.Error(w, "db error", http.StatusInternalServerError)
		return
	}
	if !s.allowTemplatePreview(clientIP(r)) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	id := r.URL.Query().Get("id")
	if !templates.ValidTemplateID(id) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	p, ok, err := s.store.GetTemplatePreview(id)
	if err != nil {
		log.Printf("template preview %s: %v", previewLogID(id), err)
		http.Error(w, "db error", http.StatusInternalServerError)
		return
	}
	if !ok {
		if err := s.buildTemplatePreview(id); err != nil {
			if err == sql.ErrNoRows {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			log.Printf("template preview %s: %v", previewLogID(id), err)
			http.Error(w, "db error", http.StatusInternalServerError)
			return
		}
		p, ok, err = s.store.GetTemplatePreview(id)
		if err != nil || !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	}
	clean := templates.CleanPreview(templates.Preview{
		Color: p.Color, Ink: p.Ink, Image: p.Image, Width: p.Width, Height: p.Height,
	})
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(clean)
}

// previewLogID is the short theme id written in a log line.
func previewLogID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
