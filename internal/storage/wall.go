package storage

import (
	"database/sql"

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

// WallRecord is one opaque wall entry. Body is ciphertext. Kind is clear
// so the server can tell a message from a reaction without reading the text.
type WallRecord struct {
	Hash   string
	PeerID string
	Prev   string
	Kind   string
	Body   []byte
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
func (s *Store) ListWallRecords(cid string) (tip string, recs []WallRecord, err error) {
	tip, err = s.WallTip(cid)
	if err != nil {
		return "", nil, err
	}
	rows, err := s.db.Query(`SELECT hash, peer_id, prev, kind, body FROM wall_records
		WHERE community_id = ? AND hidden = 0 ORDER BY seq ASC`, cid)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var rec WallRecord
		if err := rows.Scan(&rec.Hash, &rec.PeerID, &rec.Prev, &rec.Kind, &rec.Body); err != nil {
			return "", nil, err
		}
		recs = append(recs, rec)
	}
	return tip, recs, rows.Err()
}
