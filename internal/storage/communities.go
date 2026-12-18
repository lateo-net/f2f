package storage

import (
	"database/sql"
	"log"
)

// GetCreator returns the stored moderator of one community.
func (s *Store) GetCreator(cid string) (string, error) {
	var creator string
	err := s.db.QueryRow(`SELECT creator FROM communities WHERE id = ?`, cid).Scan(&creator)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return creator, err
}

// SetCreator stores the moderator of one community.
func (s *Store) SetCreator(cid, peerID string) error {
	_, err := s.db.Exec(`INSERT INTO communities (id, creator, created_at) VALUES (?, ?, strftime('%s','now'))
		ON CONFLICT(id) DO UPDATE SET creator = excluded.creator`, cid, peerID)
	return err
}

// IsBanned reports whether one peer is banned from a community.
func (s *Store) IsBanned(cid, peerID string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM bans WHERE community_id = ? AND peer_id = ?`, cid, peerID).Scan(&n)
	return n > 0, err
}

// Ban records one peer ban.
func (s *Store) Ban(cid, peerID string) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO bans (community_id, peer_id, banned_at) VALUES (?, ?, strftime('%s','now'))`, cid, peerID)
	return err
}

// Unban removes one peer ban.
func (s *Store) Unban(cid, peerID string) error {
	_, err := s.db.Exec(`DELETE FROM bans WHERE community_id = ? AND peer_id = ?`, cid, peerID)
	return err
}

// GetSetting returns one stored setting, or def when it is absent.
func (s *Store) GetSetting(key, def string) string {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if err != nil {
		return def
	}
	return v
}

// SetSetting stores one setting.
func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// LoadBans returns the banned peers of one community.
func (s *Store) LoadBans(cid string) (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT peer_id FROM bans WHERE community_id = ?`, cid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			log.Printf("scan ban: %v", err)
			continue
		}
		m[id] = true
	}
	return m, nil
}
