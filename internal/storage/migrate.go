package storage

import (
	"database/sql"
	"fmt"
	"log"
)

// schemaVersion is the newest migration. Each step runs once and is recorded.
const schemaVersion = 11

// baseSchema is migration 1: the tables that existed before numbered upgrades.
const baseSchema = `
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
`

// templatesSchema is migration 2. Older databases never created this table,
// so builtin appearances failed with "no such table: templates".
const templatesSchema = `
CREATE TABLE IF NOT EXISTS templates (
	id TEXT PRIMARY KEY,
	name TEXT,
	html TEXT,
	css TEXT,
	author TEXT,
	preferred_lang TEXT,
	created_at INTEGER
);
`

// wallsSchema is migration 3. The encrypted wall used to live only in process
// memory, so a server restart wiped it.
const wallsSchema = `
CREATE TABLE IF NOT EXISTS walls (
	community_id TEXT PRIMARY KEY,
	blob BLOB,
	updated_at INTEGER
);
`

// hooksSchema is migration 4. hooks keeps the SHA-256 of the public ingest
// token. hook_events is the short queue the moderator's client drains.
const hooksSchema = `
CREATE TABLE IF NOT EXISTS hooks (
	community_id TEXT PRIMARY KEY,
	token_hash TEXT NOT NULL,
	updated_at INTEGER
);
CREATE TABLE IF NOT EXISTS hook_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	community_id TEXT NOT NULL,
	body TEXT NOT NULL,
	created_at INTEGER
);
CREATE INDEX IF NOT EXISTS hook_events_by_community ON hook_events (community_id, id);
`

// templateHistorySchema is migration 7. One row is one accepted upload.
// template_id is the theme id. op is add or update. The stylesheet is not
// stored: the menu still shows a single theme, and this table only fills
// the history tooltip.
const templateHistorySchema = `
CREATE TABLE IF NOT EXISTS template_history (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	template_id TEXT NOT NULL DEFAULT '',
	op TEXT NOT NULL DEFAULT 'add'
);
CREATE INDEX IF NOT EXISTS template_history_by_name ON template_history (name, created_at, id);
`

// migrate applies any missing schema steps. A database created before
// schema_migrations is at version 0 and walks every step; CREATE IF NOT EXISTS
// keeps the existing rows.
func (s *Store) migrate() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY
	)`); err != nil {
		return err
	}
	v, err := s.schemaVersion()
	if err != nil {
		return err
	}
	if v < 1 {
		if _, err := s.db.Exec(baseSchema); err != nil {
			return fmt.Errorf("migration 1: %w", err)
		}
		if err := s.markSchema(1); err != nil {
			return err
		}
		log.Printf("database migration 1 applied (base)")
		v = 1
	}
	if v < 2 {
		if _, err := s.db.Exec(templatesSchema); err != nil {
			return fmt.Errorf("migration 2: %w", err)
		}
		if err := s.markSchema(2); err != nil {
			return err
		}
		log.Printf("database migration 2 applied (templates)")
		v = 2
	}
	if v < 3 {
		if _, err := s.db.Exec(wallsSchema); err != nil {
			return fmt.Errorf("migration 3: %w", err)
		}
		if err := s.markSchema(3); err != nil {
			return err
		}
		log.Printf("database migration 3 applied (walls)")
		v = 3
	}
	if v < 4 {
		if _, err := s.db.Exec(hooksSchema); err != nil {
			return fmt.Errorf("migration 4: %w", err)
		}
		if err := s.markSchema(4); err != nil {
			return err
		}
		log.Printf("database migration 4 applied (hooks)")
		v = 4
	}
	if v < 5 {
		if _, err := s.db.Exec(wallRecordsSchema); err != nil {
			return fmt.Errorf("migration 5: %w", err)
		}
		if err := s.markSchema(5); err != nil {
			return err
		}
		log.Printf("database migration 5 applied (wall records)")
		v = 5
	}
	if v < 6 {
		if _, err := s.db.Exec(wallBansSchema); err != nil {
			return fmt.Errorf("migration 6: %w", err)
		}
		if err := s.markSchema(6); err != nil {
			return err
		}
		log.Printf("database migration 6 applied (wall posting bans)")
		v = 6
	}
	if v < 7 {
		if _, err := s.db.Exec(templateHistorySchema); err != nil {
			return fmt.Errorf("migration 7: %w", err)
		}
		if err := s.seedTemplateHistory(); err != nil {
			return fmt.Errorf("migration 7: %w", err)
		}
		if err := s.markSchema(7); err != nil {
			return err
		}
		log.Printf("database migration 7 applied (template history)")
		v = 7
	}
	if v < 8 {
		if err := s.upgradeTemplateHistory(); err != nil {
			return fmt.Errorf("migration 8: %w", err)
		}
		if err := s.markSchema(8); err != nil {
			return err
		}
		log.Printf("database migration 8 applied (template history id)")
		v = 8
	}
	if v < 9 {
		if _, err := s.db.Exec(templateReportsSchema); err != nil {
			return fmt.Errorf("migration 9: %w", err)
		}
		if err := s.markSchema(9); err != nil {
			return err
		}
		log.Printf("database migration 9 applied (template reports)")
		v = 9
	}
	if v < 10 {
		if _, err := s.db.Exec(templatePreviewsSchema); err != nil {
			return fmt.Errorf("migration 10: %w", err)
		}
		if err := s.markSchema(10); err != nil {
			return err
		}
		log.Printf("database migration 10 applied (template previews)")
		v = 10
	}
	if v < 11 {
		// uploader is the peer who signed the upload. The author column stays a
		// free label and is not this user.
		has, err := s.tableHasColumn("templates", "uploader")
		if err != nil {
			return fmt.Errorf("migration 11: %w", err)
		}
		if !has {
			if _, err := s.db.Exec(`ALTER TABLE templates ADD COLUMN uploader TEXT NOT NULL DEFAULT ''`); err != nil {
				return fmt.Errorf("migration 11: %w", err)
			}
		}
		if err := s.markSchema(11); err != nil {
			return err
		}
		log.Printf("database migration 11 applied (template uploader)")
		v = 11
	}
	if v != schemaVersion {
		return fmt.Errorf("database schema %d, this server expects %d", v, schemaVersion)
	}
	return nil
}

// schemaVersion returns the highest applied migration, or 0 when none is recorded.
func (s *Store) schemaVersion() (int, error) {
	var v int
	err := s.db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&v)
	return v, err
}

// markSchema records that a migration finished.
func (s *Store) markSchema(version int) error {
	_, err := s.db.Exec(`INSERT INTO schema_migrations (version) VALUES (?)`, version)
	return err
}

// tableHasColumn reports whether a table already has a column.
// The names are fixed schema identifiers, not request input.
func (s *Store) tableHasColumn(table, column string) (bool, error) {
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}
