package storage

import (
	"database/sql"
	"errors"
	"fmt"

	"f2f/internal/protocol"
)

// communityItemReportsSchema stores only report metadata. The reported item's
// body and any report explanation remain encrypted on the owning clients.
const communityItemReportsSchema = `
CREATE TABLE IF NOT EXISTS community_item_reports (
	community_id TEXT NOT NULL,
	kind TEXT NOT NULL,
	item_id TEXT NOT NULL,
	peer_id TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	PRIMARY KEY (community_id, kind, item_id, peer_id)
);
CREATE INDEX IF NOT EXISTS community_item_reports_by_time
ON community_item_reports (community_id, kind, created_at, item_id);
`

const (
	// CommunityItemReportCap bounds the distinct reporters retained for one item.
	// Further reports are idempotent successes but are not inserted.
	CommunityItemReportCap = 32
	// CommunityItemReportListCap bounds one moderator report-list response.
	CommunityItemReportListCap = 50
)

var ErrCommunityItemOwnReport = errors.New("cannot report own community item")

// ReportCommunityItem records one member's report of an existing item. The
// author cannot report their own item, including an anonymous idea, because the
// persisted creator is still available for this authorization check. Repeating
// a report is successful without adding a row.
func (s *Store) ReportCommunityItem(cid, kind, itemID, reporter string, when int64) error {
	if !protocol.ValidCommunityItemKind(kind) || !protocol.ValidCommunityItemID(itemID) ||
		!protocol.ValidPeerIDHash(reporter) || when <= 0 {
		return fmt.Errorf("invalid community item report")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var creator string
	err = tx.QueryRow(`SELECT creator FROM community_items
		WHERE community_id = ? AND kind = ? AND id = ? AND deleted_at IS NULL`, cid, kind, itemID).Scan(&creator)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrCommunityItemNotFound
	}
	if err != nil {
		return err
	}
	if creator == reporter {
		return ErrCommunityItemOwnReport
	}

	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM community_item_reports
		WHERE community_id = ? AND kind = ? AND item_id = ? AND peer_id = ?`, cid, kind, itemID, reporter).Scan(&exists); err != nil {
		return err
	}
	if exists > 0 {
		return tx.Commit()
	}
	var count int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM community_item_reports
		WHERE community_id = ? AND kind = ? AND item_id = ?`, cid, kind, itemID).Scan(&count); err != nil {
		return err
	}
	if count >= CommunityItemReportCap {
		return tx.Commit()
	}
	if _, err := tx.Exec(`INSERT INTO community_item_reports
		(community_id, kind, item_id, peer_id, created_at) VALUES (?, ?, ?, ?, ?)`,
		cid, kind, itemID, reporter, when); err != nil {
		return err
	}
	return tx.Commit()
}

// ListCommunityItemReports returns the newest reports for one community and
// kind. Deleted items are omitted; archived items remain available to the
// moderator until they are deleted.
func (s *Store) ListCommunityItemReports(cid, kind string) ([]protocol.CommunityItemReport, error) {
	if !protocol.ValidCommunityItemKind(kind) {
		return nil, fmt.Errorf("invalid community item kind")
	}
	rows, err := s.db.Query(`SELECT r.item_id, r.kind, r.peer_id, r.created_at
		FROM community_item_reports r
		JOIN community_items i
		  ON i.community_id = r.community_id AND i.kind = r.kind AND i.id = r.item_id
		WHERE r.community_id = ? AND r.kind = ? AND i.deleted_at IS NULL
		ORDER BY r.created_at DESC, r.item_id, r.peer_id
		LIMIT ?`, cid, kind, CommunityItemReportListCap)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.CommunityItemReport, 0)
	for rows.Next() {
		var rec protocol.CommunityItemReport
		if err := rows.Scan(&rec.ItemID, &rec.Kind, &rec.PeerID, &rec.At); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// ClearCommunityItemReports dismisses all reports of one item. Only the
// persisted community moderator may do this; the item and its encrypted body
// stay in place so a later report can be listed again.
func (s *Store) ClearCommunityItemReports(cid, kind, itemID, actor string) error {
	if !protocol.ValidCommunityItemKind(kind) || !protocol.ValidCommunityItemID(itemID) {
		return fmt.Errorf("invalid community item report action")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var moderator string
	if err := tx.QueryRow(`SELECT creator FROM communities WHERE id = ?`, cid).Scan(&moderator); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrCommunityNotFound
		}
		return err
	}
	if actor != moderator {
		return ErrCommunityItemNotAllowed
	}
	var found int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM community_items
		WHERE community_id = ? AND kind = ? AND id = ? AND deleted_at IS NULL`, cid, kind, itemID).Scan(&found); err != nil {
		return err
	}
	if found == 0 {
		return ErrCommunityItemNotFound
	}
	if _, err := tx.Exec(`DELETE FROM community_item_reports
		WHERE community_id = ? AND kind = ? AND item_id = ?`, cid, kind, itemID); err != nil {
		return err
	}
	return tx.Commit()
}
