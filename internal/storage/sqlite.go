package storage

// Persists creator identity and bans in SQLite.
// No secrets or file content are stored.

import (
	"database/sql"
	"log"

	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
}

// Open opens (or creates) the community database.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate() error {
	_, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS communities (
			id TEXT PRIMARY KEY,
			creator TEXT,
			created_at INTEGER
		);
		CREATE TABLE IF NOT EXISTS bans (
			community_id TEXT,
			peer_id TEXT,
			banned_at INTEGER,
			PRIMARY KEY (community_id, peer_id)
		);
		CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY,
			value TEXT
		);
		CREATE TABLE IF NOT EXISTS file_indexes (
			community_id TEXT,
			peer_id TEXT,
			blob BLOB,
			updated_at INTEGER,
			PRIMARY KEY (community_id, peer_id)
		);
	`)
	return err
}

func (s *Store) GetCreator(cid string) (string, error) {
	var creator string
	err := s.db.QueryRow(`SELECT creator FROM communities WHERE id = ?`, cid).Scan(&creator)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return creator, err
}

func (s *Store) SetCreator(cid, peerID string) error {
	_, err := s.db.Exec(`INSERT INTO communities (id, creator, created_at) VALUES (?, ?, strftime('%s','now'))
		ON CONFLICT(id) DO UPDATE SET creator = excluded.creator`, cid, peerID)
	return err
}

func (s *Store) IsBanned(cid, peerID string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM bans WHERE community_id = ? AND peer_id = ?`, cid, peerID).Scan(&n)
	return n > 0, err
}

func (s *Store) Ban(cid, peerID string) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO bans (community_id, peer_id, banned_at) VALUES (?, ?, strftime('%s','now'))`, cid, peerID)
	return err
}

func (s *Store) Unban(cid, peerID string) error {
	_, err := s.db.Exec(`DELETE FROM bans WHERE community_id = ? AND peer_id = ?`, cid, peerID)
	return err
}

func (s *Store) GetSetting(key, def string) string {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if err != nil {
		return def
	}
	return v
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// SaveFileIndex persists an encrypted file index blob (optional).
func (s *Store) SaveFileIndex(cid, peerID string, blob []byte) error {
	_, err := s.db.Exec(`INSERT INTO file_indexes (community_id, peer_id, blob, updated_at)
		VALUES (?, ?, ?, strftime('%s','now'))
		ON CONFLICT(community_id, peer_id) DO UPDATE SET blob=excluded.blob, updated_at=excluded.updated_at`,
		cid, peerID, blob)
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
			continue
		}
		out[id] = blob
	}
	return out, nil
}

func (s *Store) SaveTemplate(id, name, html, css, author, lang string) error {
	_, err := s.db.Exec(`INSERT INTO templates (id, name, html, css, author, preferred_lang, created_at)
		VALUES (?, ?, ?, ?, ?, ?, strftime('%s','now'))
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, html=excluded.html, css=excluded.css`,
		id, name, html, css, author, lang)
	return err
}

// ListTemplates returns metadata for all global templates.
func (s *Store) ListTemplates() ([]map[string]string, error) {
	rows, err := s.db.Query(`SELECT id, name, author, preferred_lang FROM templates ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]string
	for rows.Next() {
		var id, name, author, lang string
		if err := rows.Scan(&id, &name, &author, &lang); err != nil {
			continue
		}
		out = append(out, map[string]string{"id": id, "name": name, "author": author, "preferred_lang": lang})
	}
	return out, nil
}

func (s *Store) GetTemplate(id string) (name, html, css, lang string, err error) {
	err = s.db.QueryRow(`SELECT name, html, css, preferred_lang FROM templates WHERE id = ?`, id).
		Scan(&name, &html, &css, &lang)
	return
}

func (s *Store) Close() error {
	return s.db.Close()
}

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
