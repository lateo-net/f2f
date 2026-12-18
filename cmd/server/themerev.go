package main

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"

	"f2f/internal/templates"
)

// themeCatalogRev returns the revision of uploaded theme versions.
// The value changes when a theme is added, saved again, renamed, or removed.
// light and dark are ignored, because the server rewrites them at startup.
func (s *Server) themeCatalogRev() string {
	s.mu.RLock()
	if s.themeRevReady {
		rev := s.themeRev
		s.mu.RUnlock()
		return rev
	}
	gen := s.themeRevGen
	s.mu.RUnlock()

	rev := s.computeThemeCatalogRev()

	s.mu.Lock()
	if s.themeRevGen == gen {
		s.themeRev = rev
		s.themeRevReady = true
	}
	s.mu.Unlock()
	return rev
}

// forgetThemeCatalog drops the cached revision after the theme list changes.
// The next presence or info reply computes it again.
func (s *Server) forgetThemeCatalog() {
	s.mu.Lock()
	s.themeRevReady = false
	s.themeRevGen++
	s.mu.Unlock()
}

// computeThemeCatalogRev hashes the uploaded theme ids, names, and save times.
// A database error yields an empty revision, which clients ignore.
func (s *Server) computeThemeCatalogRev() string {
	if s.store == nil {
		return ""
	}
	list, err := s.store.ListTemplates()
	if err != nil {
		return ""
	}
	lines := make([]string, 0, len(list))
	for _, row := range list {
		id := row["id"]
		if _, builtin := templates.Lookup(id); builtin || !templates.ValidTemplateID(id) {
			continue
		}
		lines = append(lines, id+"\x00"+row["name"]+"\x00"+row["created_at"])
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:8])
}
