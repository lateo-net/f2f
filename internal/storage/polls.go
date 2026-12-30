package storage

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"f2f/internal/protocol"
)

// communityItemsSchema stores opaque, client-encrypted poll and idea bodies.
// Creator is retained only for authorization and per-member limits; anonymous
// ideas never expose it in API responses.
const communityItemsSchema = `
CREATE TABLE IF NOT EXISTS community_items (
	id TEXT NOT NULL,
	community_id TEXT NOT NULL,
	kind TEXT NOT NULL,
	creator TEXT NOT NULL,
	body BLOB NOT NULL,
	anonymous INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	archived_at INTEGER,
	deleted_at INTEGER,
	PRIMARY KEY (community_id, id)
);
CREATE INDEX IF NOT EXISTS community_items_by_creator
ON community_items (community_id, kind, creator, archived_at, deleted_at);
CREATE INDEX IF NOT EXISTS community_items_by_archive
ON community_items (community_id, kind, archived_at, deleted_at);
`

var (
	ErrCommunityItemActiveLimit = errors.New("active community item limit reached")
	ErrCommunityItemNotFound    = errors.New("community item not found")
	ErrCommunityItemNotAllowed  = errors.New("community item action not allowed")
)

// newCommunityItemID returns a random 16-byte identifier encoded as 32
// lowercase hexadecimal characters.
func newCommunityItemID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// CreateCommunityItem stores one opaque poll or idea body. The active-item
// limit is checked and the insert happens in one immediate transaction, so two
// processes cannot both pass the limit for the same member.
func (s *Store) CreateCommunityItem(cid, kind, creator string, body []byte, anonymous bool, maxActive int) (protocol.CommunityItem, error) {
	if !protocol.ValidCommunityItemKind(kind) || len(body) == 0 || maxActive <= 0 {
		return protocol.CommunityItem{}, fmt.Errorf("invalid community item creation")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return protocol.CommunityItem{}, err
	}
	defer tx.Rollback()

	var moderator string
	if err := tx.QueryRow(`SELECT creator FROM communities WHERE id = ?`, cid).Scan(&moderator); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return protocol.CommunityItem{}, ErrCommunityNotFound
		}
		return protocol.CommunityItem{}, err
	}
	if creator != moderator {
		var count int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM community_items
			WHERE community_id = ? AND kind = ? AND creator = ?
			  AND archived_at IS NULL AND deleted_at IS NULL`, cid, kind, creator).Scan(&count); err != nil {
			return protocol.CommunityItem{}, err
		}
		if count >= maxActive {
			return protocol.CommunityItem{}, ErrCommunityItemActiveLimit
		}
	}

	id, err := newCommunityItemID()
	if err != nil {
		return protocol.CommunityItem{}, err
	}
	now := time.Now().Unix()
	anonymousFlag := 0
	if anonymous {
		anonymousFlag = 1
	}
	if _, err := tx.Exec(`INSERT INTO community_items
		(id, community_id, kind, creator, body, anonymous, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, id, cid, kind, creator, body, anonymousFlag, now); err != nil {
		return protocol.CommunityItem{}, err
	}
	if err := tx.Commit(); err != nil {
		return protocol.CommunityItem{}, err
	}
	return protocol.CommunityItem{
		ID: id, Kind: kind, Creator: creator, Body: body,
		Anonymous: anonymous, CreatedAt: now,
	}, nil
}

// SetCommunityItemState archives or deletes one item. Only the item creator or
// the current persisted moderator may perform the action. The role check and
// update share one transaction, so a concurrent role transfer cannot be used
// to authorize a stale action.
func (s *Store) SetCommunityItemState(cid, kind, id, actor, action string) (protocol.CommunityItem, error) {
	if !protocol.ValidCommunityItemKind(kind) || !protocol.ValidCommunityItemID(id) ||
		!protocol.ValidCommunityItemAction(action) {
		return protocol.CommunityItem{}, fmt.Errorf("invalid community item action")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return protocol.CommunityItem{}, err
	}
	defer tx.Rollback()

	var rec protocol.CommunityItem
	var archived sql.NullInt64
	var anonymous int
	err = tx.QueryRow(`SELECT id, creator, body, anonymous, created_at, archived_at
		FROM community_items
		WHERE community_id = ? AND kind = ? AND id = ? AND deleted_at IS NULL`, cid, kind, id).
		Scan(&rec.ID, &rec.Creator, &rec.Body, &anonymous, &rec.CreatedAt, &archived)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.CommunityItem{}, ErrCommunityItemNotFound
	}
	if err != nil {
		return protocol.CommunityItem{}, err
	}
	rec.Kind = kind
	rec.Anonymous = anonymous != 0
	rec.ArchivedAt = archived.Int64

	var moderator string
	if err := tx.QueryRow(`SELECT creator FROM communities WHERE id = ?`, cid).Scan(&moderator); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return protocol.CommunityItem{}, ErrCommunityNotFound
		}
		return protocol.CommunityItem{}, err
	}
	if actor != rec.Creator && actor != moderator {
		return protocol.CommunityItem{}, ErrCommunityItemNotAllowed
	}

	now := time.Now().Unix()
	switch action {
	case protocol.CommunityItemArchive:
		if rec.ArchivedAt == 0 {
			if _, err := tx.Exec(`UPDATE community_items SET archived_at = ?
				WHERE community_id = ? AND kind = ? AND id = ? AND deleted_at IS NULL`, now, cid, kind, id); err != nil {
				return protocol.CommunityItem{}, err
			}
			rec.ArchivedAt = now
		}
	case protocol.CommunityItemDelete:
		if _, err := tx.Exec(`UPDATE community_items SET deleted_at = ?
			WHERE community_id = ? AND kind = ? AND id = ? AND deleted_at IS NULL`, now, cid, kind, id); err != nil {
			return protocol.CommunityItem{}, err
		}
		// Reports belong to the item's lifecycle. Removing them with the item
		// prevents a moderator report list from pointing at deleted content.
		if _, err := tx.Exec(`DELETE FROM community_item_reports
			WHERE community_id = ? AND kind = ? AND item_id = ?`, cid, kind, id); err != nil {
			return protocol.CommunityItem{}, err
		}
		if _, err := tx.Exec(`DELETE FROM community_item_responses
			WHERE community_id = ? AND item_kind = ? AND item_id = ?`, cid, kind, id); err != nil {
			return protocol.CommunityItem{}, err
		}
		rec.DeletedAt = now
	}
	if err := tx.Commit(); err != nil {
		return protocol.CommunityItem{}, err
	}
	return rec, nil
}

// ListCommunityItems returns active items when archived is false, or archived
// items when archived is true. Deleted items are never returned. Bodies remain
// opaque ciphertext; the handler decides whether creator metadata is visible.
func (s *Store) ListCommunityItems(cid, kind string, archived bool) ([]protocol.CommunityItem, error) {
	if !protocol.ValidCommunityItemKind(kind) {
		return nil, fmt.Errorf("invalid community item kind")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// The report count is metadata only; it never opens the encrypted body.
	query := `SELECT id, creator, body, anonymous, created_at, archived_at,
		(SELECT COUNT(*) FROM community_item_reports r
		 WHERE r.community_id = community_items.community_id AND r.kind = community_items.kind
		   AND r.item_id = community_items.id)
		FROM community_items
		WHERE community_id = ? AND kind = ? AND deleted_at IS NULL AND archived_at IS NULL
		ORDER BY created_at, id`
	if archived {
		query = `SELECT id, creator, body, anonymous, created_at, archived_at,
			(SELECT COUNT(*) FROM community_item_reports r
			 WHERE r.community_id = community_items.community_id AND r.kind = community_items.kind
			   AND r.item_id = community_items.id)
			FROM community_items
			WHERE community_id = ? AND kind = ? AND deleted_at IS NULL AND archived_at IS NOT NULL
			ORDER BY archived_at, id`
	}
	rows, err := tx.Query(query, cid, kind)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.CommunityItem, 0)
	for rows.Next() {
		var rec protocol.CommunityItem
		var anonymous int
		var archivedAt sql.NullInt64
		if err := rows.Scan(&rec.ID, &rec.Creator, &rec.Body, &anonymous, &rec.CreatedAt, &archivedAt, &rec.ReportCount); err != nil {
			rows.Close()
			return nil, err
		}
		rec.Kind = kind
		rec.Anonymous = anonymous != 0
		rec.ArchivedAt = archivedAt.Int64
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// ListAllCommunityItems returns every non-deleted poll and idea, including
// archived ones. A secret rotation rewrites those opaque bodies.
func (s *Store) ListAllCommunityItems(cid string) ([]protocol.CommunityItem, error) {
	rows, err := s.db.Query(`SELECT id, kind, creator, body, anonymous, created_at, archived_at
		FROM community_items WHERE community_id = ? AND deleted_at IS NULL
		ORDER BY created_at, id`, cid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.CommunityItem, 0)
	for rows.Next() {
		var rec protocol.CommunityItem
		var anonymous int
		var archivedAt sql.NullInt64
		if err := rows.Scan(&rec.ID, &rec.Kind, &rec.Creator, &rec.Body, &anonymous, &rec.CreatedAt, &archivedAt); err != nil {
			return nil, err
		}
		rec.Anonymous = anonymous != 0
		rec.ArchivedAt = archivedAt.Int64
		out = append(out, rec)
	}
	return out, rows.Err()
}

// CommunityItemRekey is one replacement ciphertext for a stored poll or idea.
type CommunityItemRekey struct {
	Kind string
	ID   string
	Body []byte
}

// ReplaceCommunityItemBodies stores new opaque bodies for the listed items.
// Unknown or deleted items are refused so a partial rewrite cannot succeed.
func (s *Store) ReplaceCommunityItemBodies(cid string, items []CommunityItemRekey) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, item := range items {
		if !protocol.ValidCommunityItemKind(item.Kind) || !protocol.ValidCommunityItemID(item.ID) || len(item.Body) == 0 {
			return fmt.Errorf("invalid community item rekey")
		}
		result, err := tx.Exec(`UPDATE community_items SET body = ?
			WHERE community_id = ? AND kind = ? AND id = ? AND deleted_at IS NULL`,
			item.Body, cid, item.Kind, item.ID)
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
