package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"fmt"
	"strconv"

	"f2f/internal/protocol"
)

// wallRecordsSchema is migration 5. Each accepted write is one row.
// The older walls table stays as a legacy ciphertext prefix and is not rewritten.
// seq is the row order. (community_id, hash) is unique.
// hidden rows still count toward the chain tip and the size quota, so a
// withdrawal cannot reset either one.
const wallRecordsSchema = `
CREATE TABLE IF NOT EXISTS wall_records (
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	community_id TEXT NOT NULL,
	hash TEXT NOT NULL,
	peer_id TEXT NOT NULL,
	prev TEXT NOT NULL,
	kind TEXT NOT NULL,
	body BLOB,
	hidden INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER,
	UNIQUE (community_id, hash)
);
CREATE INDEX IF NOT EXISTS wall_records_by_community ON wall_records (community_id, seq);
`

// wallBansSchema stores per-community revocations of the wall posting privilege.
const wallBansSchema = `
CREATE TABLE IF NOT EXISTS wall_bans (
	community_id TEXT NOT NULL,
	peer_id TEXT NOT NULL,
	banned_at INTEGER NOT NULL,
	PRIMARY KEY (community_id, peer_id)
);
`

// BanWallPoster revokes one peer's ability to publish wall messages.
func (s *Store) BanWallPoster(cid, peerID string) error {
	_, err := s.db.Exec(`INSERT INTO wall_bans (community_id, peer_id, banned_at)
		VALUES (?, ?, strftime('%s','now')) ON CONFLICT(community_id, peer_id)
		DO UPDATE SET banned_at = excluded.banned_at`, cid, peerID)
	return err
}

// UnbanWallPoster restores one peer's ability to publish wall messages.
func (s *Store) UnbanWallPoster(cid, peerID string) error {
	_, err := s.db.Exec(`DELETE FROM wall_bans WHERE community_id = ? AND peer_id = ?`, cid, peerID)
	return err
}

// IsWallPosterBanned reports whether a peer has lost the wall posting privilege.
func (s *Store) IsWallPosterBanned(cid, peerID string) (bool, error) {
	var found int
	err := s.db.QueryRow(`SELECT 1 FROM wall_bans WHERE community_id = ? AND peer_id = ?`, cid, peerID).Scan(&found)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

// ListWallBannedPosters returns peer ids whose wall posting privilege is revoked.
func (s *Store) ListWallBannedPosters(cid string) ([]string, error) {
	rows, err := s.db.Query(`SELECT peer_id FROM wall_bans WHERE community_id = ? ORDER BY banned_at, peer_id`, cid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var peers []string
	for rows.Next() {
		var peer string
		if err := rows.Scan(&peer); err != nil {
			return nil, err
		}
		peers = append(peers, peer)
	}
	return peers, rows.Err()
}

// WallRecord is one opaque wall entry. Body is ciphertext. Kind is clear
// so the server can tell a message from a reaction without reading the text.
// At is the unix time the server stored the row. It is not inside the ciphertext.
// Hidden is set when the row was withdrawn; a rekey still rewrites that row.
type WallRecord struct {
	Hash   string
	PeerID string
	Prev   string
	Kind   string
	Body   []byte
	Hidden bool
	At     int64
}

// AppendWallRecord adds one record when prev is the current tip.
// maxCount and maxBytes count every row, including hidden ones.
// state is "ok", "conflict" (tip is the real previous hash), or "full".
// The body is never written to the log by this function.
func (s *Store) AppendWallRecord(cid, peer, prev, kind string, body []byte, maxCount int, maxBytes int64) (hash, tip, state string, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", "", "", err
	}
	defer tx.Rollback()

	current, err := wallTipTx(tx, cid)
	if err != nil {
		return "", "", "", err
	}
	if current != prev {
		return "", current, "conflict", nil
	}
	var n int
	var total int64
	err = tx.QueryRow(`SELECT COUNT(*), COALESCE(SUM(LENGTH(body)), 0) FROM wall_records WHERE community_id = ?`, cid).Scan(&n, &total)
	if err != nil {
		return "", "", "", err
	}
	if (maxCount > 0 && n >= maxCount) || (maxBytes > 0 && total+int64(len(body)) > maxBytes) {
		return "", current, "full", nil
	}
	hash = protocol.WallRecordHash(cid, peer, prev, kind, body)
	_, err = tx.Exec(`INSERT INTO wall_records (community_id, hash, peer_id, prev, kind, body, hidden, created_at)
		VALUES (?, ?, ?, ?, ?, ?, 0, strftime('%s','now'))`, cid, hash, peer, prev, kind, body)
	if err != nil {
		return "", "", "", err
	}
	if err := tx.Commit(); err != nil {
		return "", "", "", err
	}
	return hash, hash, "ok", nil
}

// wallTipTx reads the hash of the last row, hidden or not.
func wallTipTx(tx *sql.Tx, cid string) (string, error) {
	var tip string
	err := tx.QueryRow(`SELECT hash FROM wall_records WHERE community_id = ? ORDER BY seq DESC LIMIT 1`, cid).Scan(&tip)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return tip, err
}

// WallTip is the hash a new record must name as prev.
// An empty string means the chain has no rows yet. Hidden rows still count.
func (s *Store) WallTip(cid string) (string, error) {
	var tip string
	err := s.db.QueryRow(`SELECT hash FROM wall_records WHERE community_id = ? ORDER BY seq DESC LIMIT 1`, cid).Scan(&tip)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return tip, err
}

// WallRevision returns a opaque revision of the persisted wall state. The
// sequence and hidden-count tuple changes for every append and for every
// visible-to-hidden transition, including changes made by another process.
// An empty wall has revision zero so existing clients keep their initial state.
func (s *Store) WallRevision(cid string) (uint64, error) {
	var maxSeq, count, hidden int64
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0), COUNT(*), COALESCE(SUM(hidden), 0)
		FROM wall_records WHERE community_id = ?`, cid).Scan(&maxSeq, &count, &hidden); err != nil {
		return 0, err
	}
	var epoch int64
	if err := s.db.QueryRow(`SELECT COALESCE(wall_epoch, 0) FROM communities WHERE id = ?`, cid).Scan(&epoch); err != nil && err != sql.ErrNoRows {
		return 0, err
	}
	if maxSeq == 0 && count == 0 && hidden == 0 && epoch == 0 {
		return 0, nil
	}
	material := strconv.FormatInt(maxSeq, 10) + ":" + strconv.FormatInt(count, 10) + ":" + strconv.FormatInt(hidden, 10) + ":" + strconv.FormatInt(epoch, 10)
	sum := sha256.Sum256([]byte(material))
	return binary.BigEndian.Uint64(sum[:8]), nil
}

// LookupWallRecord reports who wrote a record and whether it is already hidden.
func (s *Store) LookupWallRecord(cid, hash string) (peer string, hidden, found bool, err error) {
	var flag int
	err = s.db.QueryRow(`SELECT peer_id, hidden FROM wall_records WHERE community_id = ? AND hash = ?`, cid, hash).Scan(&peer, &flag)
	if err == sql.ErrNoRows {
		return "", false, false, nil
	}
	if err != nil {
		return "", false, false, err
	}
	return peer, flag != 0, true, nil
}

// HideWallRecord marks one record so a later list omits it.
// The chain tip does not change. Hiding a row that is already hidden is success.
func (s *Store) HideWallRecord(cid, hash string) error {
	_, err := s.db.Exec(`UPDATE wall_records SET hidden = 1 WHERE community_id = ? AND hash = ?`, cid, hash)
	return err
}

// ListWallRecords returns the visible records in chain order, plus the tip.
// The tip is the last row even when that row is hidden, so the next append
// still links. A missing community is an empty list and an empty tip.
// At is the row's created_at. A missing time stays zero.
func (s *Store) ListWallRecords(cid string) (tip string, recs []WallRecord, err error) {
	// Read the tip and the visible rows from one immediate transaction. An
	// append between the two old queries could otherwise pair a new tip with an
	// older list, which makes clients validate the wrong chain state.
	tx, err := s.db.Begin()
	if err != nil {
		return "", nil, err
	}
	defer tx.Rollback()
	tip, err = wallTipTx(tx, cid)
	if err != nil {
		return "", nil, err
	}
	rows, err := tx.Query(`SELECT hash, peer_id, prev, kind, body, created_at FROM wall_records
		WHERE community_id = ? AND hidden = 0 ORDER BY seq ASC`, cid)
	if err != nil {
		return "", nil, err
	}
	for rows.Next() {
		var rec WallRecord
		var at sql.NullInt64
		if err := rows.Scan(&rec.Hash, &rec.PeerID, &rec.Prev, &rec.Kind, &rec.Body, &at); err != nil {
			rows.Close()
			return "", nil, err
		}
		if at.Valid {
			rec.At = at.Int64
		}
		recs = append(recs, rec)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", nil, err
	}
	rows.Close()
	if err := tx.Commit(); err != nil {
		return "", nil, err
	}
	return tip, recs, nil
}

// LoadWall returns the encrypted wall, or nil when this community has none yet.
func (s *Store) LoadWall(cid string) ([]byte, error) {
	var blob []byte
	err := s.db.QueryRow(`SELECT blob FROM walls WHERE community_id = ?`, cid).Scan(&blob)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return blob, err
}

// ListAllWallRecords returns every chain row, including hidden ones, in seq
// order. A rekey must rewrite withdrawn records too, because their hashes
// still link the tip.
func (s *Store) ListAllWallRecords(cid string) ([]WallRecord, error) {
	rows, err := s.db.Query(`SELECT hash, peer_id, prev, kind, body, hidden, created_at
		FROM wall_records WHERE community_id = ? ORDER BY seq ASC`, cid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var recs []WallRecord
	for rows.Next() {
		var rec WallRecord
		var hidden int
		var at sql.NullInt64
		if err := rows.Scan(&rec.Hash, &rec.PeerID, &rec.Prev, &rec.Kind, &rec.Body, &hidden, &at); err != nil {
			return nil, err
		}
		rec.Hidden = hidden != 0
		if at.Valid {
			rec.At = at.Int64
		}
		recs = append(recs, rec)
	}
	return recs, rows.Err()
}

// WallRekey is one replacement ciphertext for an existing chain row.
// Hash is the current record hash. Body is the new opaque ciphertext.
type WallRekey struct {
	Hash string
	Body []byte
}

// ReplaceWallChain rewrites every record body and rebuilds the hash chain.
// expectedTip must still be the current tip, so a concurrent append is refused.
// The legacy blob is replaced when legacy is non-nil. wall_epoch is incremented
// so clients reload the rewritten chain.
func (s *Store) ReplaceWallChain(cid, expectedTip string, replacements []WallRekey, legacy []byte) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	tip, err := wallTipTx(tx, cid)
	if err != nil {
		return err
	}
	if tip != expectedTip {
		return fmt.Errorf("wall tip changed")
	}
	rows, err := tx.Query(`SELECT seq, hash, peer_id, kind FROM wall_records
		WHERE community_id = ? ORDER BY seq ASC`, cid)
	if err != nil {
		return err
	}
	type row struct {
		seq  int64
		hash string
		peer string
		kind string
	}
	var stored []row
	for rows.Next() {
		var rec row
		if err := rows.Scan(&rec.seq, &rec.hash, &rec.peer, &rec.kind); err != nil {
			rows.Close()
			return err
		}
		stored = append(stored, rec)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(stored) != len(replacements) {
		return fmt.Errorf("wall rekey count mismatch")
	}
	byHash := make(map[string][]byte, len(replacements))
	for _, item := range replacements {
		if item.Hash == "" || len(item.Body) == 0 {
			return fmt.Errorf("invalid wall rekey")
		}
		if _, exists := byHash[item.Hash]; exists {
			return fmt.Errorf("duplicate wall rekey")
		}
		byHash[item.Hash] = item.Body
	}
	prev := ""
	for _, rec := range stored {
		body, ok := byHash[rec.hash]
		if !ok {
			return fmt.Errorf("wall rekey missing record")
		}
		hash := protocol.WallRecordHash(cid, rec.peer, prev, rec.kind, body)
		if _, err := tx.Exec(`UPDATE wall_records SET hash = ?, prev = ?, body = ? WHERE seq = ? AND community_id = ?`,
			hash, prev, body, rec.seq, cid); err != nil {
			return err
		}
		prev = hash
	}
	if legacy != nil {
		if _, err := tx.Exec(`INSERT INTO walls (community_id, blob, updated_at) VALUES (?, ?, strftime('%s','now'))
			ON CONFLICT(community_id) DO UPDATE SET blob = excluded.blob, updated_at = excluded.updated_at`, cid, legacy); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE communities SET wall_epoch = wall_epoch + 1 WHERE id = ?`, cid); err != nil {
		return err
	}
	return tx.Commit()
}
