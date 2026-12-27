package storage

import (
	"fmt"

	"f2f/internal/protocol"
)

// CountCommunityItems returns the number of active or archived items of one
// kind. It reads metadata only and never loads an encrypted body.
func (s *Store) CountCommunityItems(cid, kind string, archived bool) (int, error) {
	if !protocol.ValidCommunityItemKind(kind) {
		return 0, fmt.Errorf("invalid community item kind")
	}
	archiveClause := `archived_at IS NULL`
	if archived {
		archiveClause = `archived_at IS NOT NULL`
	}
	var count int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM community_items
		WHERE community_id = ? AND kind = ? AND deleted_at IS NULL AND `+archiveClause, cid, kind).Scan(&count)
	return count, err
}
