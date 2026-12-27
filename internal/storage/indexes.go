package storage

import (
	"database/sql"
	"fmt"
)

// PutFileIndex stores one encrypted index when the community is under limit.
// Replacing this peer's index is allowed. accepted is false when a new peer
// would pass limit. The check and the write share one immediate transaction,
// so two simultaneous first uploads cannot both pass the cap.
func (s *Store) PutFileIndex(cid, peerID string, blob []byte, limit int) (accepted bool, err error) {
	if limit <= 0 {
		return false, fmt.Errorf("index cap")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var others int
	// Every stored index except this peer's. A peer who already has one
	// does not consume a second slot by replacing it.
	err = tx.QueryRow(`SELECT COUNT(*) FROM file_indexes WHERE community_id = ? AND peer_id != ?`, cid, peerID).Scan(&others)
	if err != nil {
		return false, err
	}
	if others >= limit {
		return false, nil
	}
	_, err = tx.Exec(`INSERT INTO file_indexes (community_id, peer_id, blob, updated_at)
		VALUES (?, ?, ?, strftime('%s','now'))
		ON CONFLICT(community_id, peer_id) DO UPDATE SET blob=excluded.blob, updated_at=excluded.updated_at`,
		cid, peerID, blob)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// DeleteFileIndex removes one peer's encrypted index for a community.
func (s *Store) DeleteFileIndex(cid, peerID string) error {
	_, err := s.db.Exec(`DELETE FROM file_indexes WHERE community_id = ? AND peer_id = ?`, cid, peerID)
	return err
}

// LeavePeer removes a departing peer's index and, when expectedCreator is
// non-empty, clears that creator role in the same SQLite transaction. If the
// index delete fails, the role update is rolled back too. The expected creator
// condition prevents a concurrent role transfer from being cleared by a stale
// departure request.
func (s *Store) LeavePeer(cid, peerID, expectedCreator string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRow(`SELECT 1 FROM communities WHERE id = ?`, cid).Scan(&exists); err != nil {
		if err == sql.ErrNoRows {
			return ErrCommunityNotFound
		}
		return err
	}
	if expectedCreator != "" {
		result, err := tx.Exec(`UPDATE communities SET creator = '' WHERE id = ? AND creator = ?`, cid, expectedCreator)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrCommunityNotFound
		}
	}
	if _, err := tx.Exec(`DELETE FROM file_indexes WHERE community_id = ? AND peer_id = ?`, cid, peerID); err != nil {
		return err
	}
	return tx.Commit()
}

// PurgeFileIndexesBefore deletes persisted indexes whose server receipt time predates cutoff.
func (s *Store) PurgeFileIndexesBefore(cutoff int64) (int64, error) {
	result, err := s.db.Exec(`DELETE FROM file_indexes WHERE updated_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	return n, err
}

// FileIndex returns one peer's stored blob.
// A missing row returns nil and no error, so the caller can tell "absent" from a read failure.
func (s *Store) FileIndex(cid, peerID string) ([]byte, error) {
	var blob []byte
	err := s.db.QueryRow(`SELECT blob FROM file_indexes WHERE community_id = ? AND peer_id = ?`, cid, peerID).Scan(&blob)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return blob, err
}

// FileIndexUpdatedAt returns the server receipt time of one index.
// A missing row returns 0 and no error. The blob is not loaded.
func (s *Store) FileIndexUpdatedAt(cid, peerID string) (int64, error) {
	var ts int64
	err := s.db.QueryRow(`SELECT updated_at FROM file_indexes WHERE community_id = ? AND peer_id = ?`, cid, peerID).Scan(&ts)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return ts, err
}

// TouchFileIndex refreshes the receipt time of an existing row.
// The blob is left as it is. A missing row is not an error.
func (s *Store) TouchFileIndex(cid, peerID string) error {
	_, err := s.db.Exec(`UPDATE file_indexes SET updated_at = strftime('%s','now') WHERE community_id = ? AND peer_id = ?`, cid, peerID)
	return err
}

// LoadFileIndexes returns persisted encrypted indexes for a community.
func (s *Store) LoadFileIndexes(cid string) (map[string][]byte, error) {
	rows, err := s.db.Query(`SELECT peer_id, blob FROM file_indexes WHERE community_id = ?`, cid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]byte)
	for rows.Next() {
		var id string
		var blob []byte
		if err := rows.Scan(&id, &blob); err != nil {
			return nil, err
		}
		out[id] = blob
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
