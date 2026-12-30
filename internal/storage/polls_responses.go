package storage

import (
	"database/sql"
	"errors"
	"fmt"

	"f2f/internal/protocol"
)

// communityItemResponsesSchema stores opaque votes and reactions. One row is
// one member's current response to one item; updating replaces the ciphertext.
const communityItemResponsesSchema = `
CREATE TABLE IF NOT EXISTS community_item_responses (
	community_id TEXT NOT NULL,
	item_kind TEXT NOT NULL,
	item_id TEXT NOT NULL,
	peer_id TEXT NOT NULL,
	response_kind TEXT NOT NULL,
	body BLOB NOT NULL,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY (community_id, item_kind, item_id, peer_id, response_kind)
);
CREATE INDEX IF NOT EXISTS community_item_responses_by_item
ON community_item_responses (community_id, item_kind, response_kind, item_id, updated_at);
`

const (
	// CommunityItemResponseCap bounds the distinct members whose current
	// response is retained for one item. Existing members may change a response.
	CommunityItemResponseCap = 200
	// CommunityItemResponseListCap bounds one response-list response.
	CommunityItemResponseListCap = 4096
)

var (
	ErrCommunityItemArchived      = errors.New("community item is archived")
	ErrCommunityItemResponseLimit = errors.New("community item response limit reached")
)

// SetCommunityItemResponse records or replaces one member's vote or reaction.
// Only active items accept new responses; archived items keep their results
// readable but cannot be changed. The body remains opaque to the server.
func (s *Store) SetCommunityItemResponse(cid, kind, itemID, responseKind, peerID string, body []byte, when int64) error {
	if !protocol.ValidCommunityItemResponseKind(kind, responseKind) ||
		!protocol.ValidCommunityItemID(itemID) || !protocol.ValidPeerIDHash(peerID) ||
		len(body) == 0 || when <= 0 {
		return fmt.Errorf("invalid community item response")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var archived sql.NullInt64
	err = tx.QueryRow(`SELECT archived_at FROM community_items
		WHERE community_id = ? AND kind = ? AND id = ? AND deleted_at IS NULL`, cid, kind, itemID).Scan(&archived)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrCommunityItemNotFound
	}
	if err != nil {
		return err
	}
	if archived.Valid {
		return ErrCommunityItemArchived
	}

	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM community_item_responses
		WHERE community_id = ? AND item_kind = ? AND item_id = ? AND peer_id = ? AND response_kind = ?`,
		cid, kind, itemID, peerID, responseKind).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		var count int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM community_item_responses
			WHERE community_id = ? AND item_kind = ? AND item_id = ? AND response_kind = ?`,
			cid, kind, itemID, responseKind).Scan(&count); err != nil {
			return err
		}
		if count >= CommunityItemResponseCap {
			return ErrCommunityItemResponseLimit
		}
	}
	if _, err := tx.Exec(`INSERT INTO community_item_responses
		(community_id, item_kind, item_id, peer_id, response_kind, body, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(community_id, item_kind, item_id, peer_id, response_kind)
		DO UPDATE SET body = excluded.body, updated_at = excluded.updated_at`,
		cid, kind, itemID, peerID, responseKind, body, when); err != nil {
		return err
	}
	return tx.Commit()
}

// ListCommunityItemResponses returns the current responses for active or
// archived items. Deleted items are omitted, and bodies remain ciphertext.
func (s *Store) ListCommunityItemResponses(cid, kind, responseKind string, archived bool) ([]protocol.CommunityItemResponse, error) {
	if !protocol.ValidCommunityItemResponseKind(kind, responseKind) {
		return nil, fmt.Errorf("invalid community item response kind")
	}
	archiveClause := `i.archived_at IS NULL`
	if archived {
		archiveClause = `i.archived_at IS NOT NULL`
	}
	query := `SELECT r.item_id, r.item_kind, r.peer_id, r.body, r.updated_at
		FROM community_item_responses r
		JOIN community_items i
		  ON i.community_id = r.community_id AND i.kind = r.item_kind AND i.id = r.item_id
		WHERE r.community_id = ? AND r.item_kind = ? AND r.response_kind = ?
		  AND i.deleted_at IS NULL AND ` + archiveClause + `
		ORDER BY r.updated_at, r.item_id, r.peer_id
		LIMIT ?`
	rows, err := s.db.Query(query, cid, kind, responseKind, CommunityItemResponseListCap)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.CommunityItemResponse, 0)
	for rows.Next() {
		var rec protocol.CommunityItemResponse
		if err := rows.Scan(&rec.ItemID, &rec.Kind, &rec.PeerID, &rec.Body, &rec.At); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// CommunityItemResponseRekey is one replacement ciphertext for a stored vote
// or reaction. ResponseKind is vote or reaction.
type CommunityItemResponseRekey struct {
	ItemKind     string
	ItemID       string
	PeerID       string
	ResponseKind string
	Body         []byte
}

// ListAllCommunityItemResponses returns every stored vote and reaction for
// non-deleted items, including archived ones.
func (s *Store) ListAllCommunityItemResponses(cid string) ([]CommunityItemResponseRekey, error) {
	rows, err := s.db.Query(`SELECT r.item_kind, r.item_id, r.peer_id, r.response_kind, r.body
		FROM community_item_responses r
		JOIN community_items i
		  ON i.community_id = r.community_id AND i.kind = r.item_kind AND i.id = r.item_id
		WHERE r.community_id = ? AND i.deleted_at IS NULL
		ORDER BY r.item_kind, r.item_id, r.peer_id, r.response_kind`, cid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CommunityItemResponseRekey
	for rows.Next() {
		var rec CommunityItemResponseRekey
		if err := rows.Scan(&rec.ItemKind, &rec.ItemID, &rec.PeerID, &rec.ResponseKind, &rec.Body); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// ReplaceCommunityItemResponseBodies stores new opaque response bodies.
// A missing row is refused so a partial rewrite cannot succeed.
func (s *Store) ReplaceCommunityItemResponseBodies(cid string, items []CommunityItemResponseRekey) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, item := range items {
		if !protocol.ValidCommunityItemResponseKind(item.ItemKind, item.ResponseKind) ||
			!protocol.ValidCommunityItemID(item.ItemID) || !protocol.ValidPeerIDHash(item.PeerID) ||
			len(item.Body) == 0 {
			return fmt.Errorf("invalid community item response rekey")
		}
		result, err := tx.Exec(`UPDATE community_item_responses SET body = ?
			WHERE community_id = ? AND item_kind = ? AND item_id = ? AND peer_id = ? AND response_kind = ?`,
			item.Body, cid, item.ItemKind, item.ItemID, item.PeerID, item.ResponseKind)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrCommunityItemNotFound
		}
	}
	return tx.Commit()
}
