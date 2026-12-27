package storage

import (
	"database/sql"
	"fmt"
)

// hookQueueCap is how many notices one community keeps. Older ones are dropped.
const hookQueueCap = 16

// hookBodyCap refuses a notice that is already far past the clipped text.
const hookBodyCap = 4096

// SetHook stores the SHA-256 hex digest of a workflow token.
// A new digest replaces the previous one. Notices already queued stay.
func (s *Store) SetHook(cid, tokenHash string) error {
	_, err := s.db.Exec(`INSERT INTO hooks (community_id, token_hash, updated_at) VALUES (?, ?, strftime('%s','now'))
		ON CONFLICT(community_id) DO UPDATE SET token_hash = excluded.token_hash, updated_at = excluded.updated_at`,
		cid, tokenHash)
	return err
}

// ClearHook removes the token digest and every notice still waiting.
func (s *Store) ClearHook(cid string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM hooks WHERE community_id = ?`, cid); err != nil {
		tx.Rollback()
		return err
	}
	if _, err := tx.Exec(`DELETE FROM hook_events WHERE community_id = ?`, cid); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// HookEnabled reports whether this community has a workflow token.
func (s *Store) HookEnabled(cid string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM hooks WHERE community_id = ?`, cid).Scan(&n)
	return n > 0, err
}

// HookCommunity returns the community that owns this token digest.
// An unknown digest returns an empty id and no error.
func (s *Store) HookCommunity(tokenHash string) (string, error) {
	var cid string
	err := s.db.QueryRow(`SELECT community_id FROM hooks WHERE token_hash = ?`, tokenHash).Scan(&cid)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return cid, err
}

// QueueHookEvent appends a notice for the community that owns tokenHash.
// queued is false when the digest is unknown. The queue keeps the newest notices.
func (s *Store) QueueHookEvent(tokenHash, body string) (cid string, queued bool, err error) {
	if len(body) == 0 || len(body) > hookBodyCap {
		return "", false, fmt.Errorf("hook body refused")
	}
	// Look up the owner and insert in one immediate transaction. SQLite's
	// _txlock=immediate setting serializes this with SetHook and ClearHook:
	// a token revoked before the insert is not found, and a revocation after
	// the insert clears the new notice before the transaction commits.
	tx, err := s.db.Begin()
	if err != nil {
		return "", false, err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`INSERT INTO hook_events (community_id, body, created_at)
		SELECT community_id, ?, strftime('%s','now') FROM hooks WHERE token_hash = ?`, body, tokenHash)
	if err != nil {
		return "", false, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return "", false, err
	}
	if n == 0 {
		return "", false, nil
	}
	if err := tx.QueryRow(`SELECT community_id FROM hooks WHERE token_hash = ?`, tokenHash).Scan(&cid); err != nil {
		return "", false, err
	}
	// OFFSET skips the newest rows, so this deletes only the overflow.
	if _, err := tx.Exec(`DELETE FROM hook_events WHERE id IN (
		SELECT id FROM hook_events WHERE community_id = ? ORDER BY id DESC LIMIT -1 OFFSET ?
	)`, cid, hookQueueCap); err != nil {
		return "", false, err
	}
	if err := tx.Commit(); err != nil {
		return "", false, err
	}
	return cid, true, nil
}

// TakeHooks returns the oldest waiting notices and deletes them.
// A crash after the commit and before the client publishes drops those notices.
func (s *Store) TakeHooks(cid string, limit int) ([]string, error) {
	if limit <= 0 || limit > hookQueueCap {
		limit = hookQueueCap
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT id, body FROM hook_events WHERE community_id = ? ORDER BY id ASC LIMIT ?`, cid, limit)
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	var ids []int64
	out := []string{}
	for rows.Next() {
		var id int64
		var body string
		if err := rows.Scan(&id, &body); err != nil {
			rows.Close()
			tx.Rollback()
			return nil, err
		}
		ids = append(ids, id)
		out = append(out, body)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		tx.Rollback()
		return nil, err
	}
	for _, id := range ids {
		if _, err := tx.Exec(`DELETE FROM hook_events WHERE id = ?`, id); err != nil {
			tx.Rollback()
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}
