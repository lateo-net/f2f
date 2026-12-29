//go:build linux

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"

	"f2f/internal/templates"
)

// themeCatalogRev returns the revision of uploaded theme versions. It reads
// SQLite on every call so a write made by another server process is visible on
// the next presence or info response; a process-local invalidation alone would
// leave connected clients with a stale hint.
func (s *Server) themeCatalogRev() string {
	return s.computeThemeCatalogRev()
}

// computeThemeCatalogRev hashes the uploaded theme ids, names, save times, and
// monotonic versions. A database error yields an empty revision, which clients ignore.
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
		lines = append(lines, id+"\x00"+row["name"]+"\x00"+row["created_at"]+"\x00"+row["version"])
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:8])
}
