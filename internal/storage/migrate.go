package storage

import (
	"database/sql"
	"fmt"
	"log"
)

// schemaVersion is the newest migration. Each step runs once and is recorded.
const schemaVersion = 17

// migrationDB is implemented by sql.DB, sql.Tx, and sql.Conn. Migration steps
// run on one transaction so concurrent opens cannot interleave DDL statements.
type migrationDB interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// migrationRunner binds the fixed schema operations to one database
// transaction. It is separate from Store so normal requests never share a
// migration transaction with unrelated storage work.
type migrationRunner struct {
	db       migrationDB
	messages []string
}

// logf records a migration message until the transaction commits. A rolled
// back migration must not claim that its schema changes were applied.
func (m *migrationRunner) logf(format string, args ...any) {
	m.messages = append(m.messages, fmt.Sprintf(format, args...))
}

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

// migrate applies any missing schema steps in one immediate SQLite
// transaction. Serializing the whole upgrade prevents two opens from
// interleaving ALTER TABLE statements or backfills; the DSN makes Begin take
// the write lock immediately, so the second opener waits instead of racing.
func (s *Store) migrate() error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin migration transaction: %w", err)
	}
	defer tx.Rollback()
	m := &migrationRunner{db: tx}
	if err := m.migrate(); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, message := range m.messages {
		log.Print(message)
	}
	return nil
}

func (m *migrationRunner) migrate() error {
	if _, err := m.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY
	)`); err != nil {
		return err
	}
	v, err := m.schemaVersion()
	if err != nil {
		return err
	}
	if v < 1 {
		if _, err := m.db.Exec(baseSchema); err != nil {
			return fmt.Errorf("migration 1: %w", err)
		}
		if err := m.markSchema(1); err != nil {
			return err
		}
		m.logf("database migration 1 applied (base)")
		v = 1
	}
	if v < 2 {
		if _, err := m.db.Exec(templatesSchema); err != nil {
			return fmt.Errorf("migration 2: %w", err)
		}
		if err := m.markSchema(2); err != nil {
			return err
		}
		m.logf("database migration 2 applied (templates)")
		v = 2
	}
	if v < 3 {
		if _, err := m.db.Exec(wallsSchema); err != nil {
			return fmt.Errorf("migration 3: %w", err)
		}
		if err := m.markSchema(3); err != nil {
			return err
		}
		m.logf("database migration 3 applied (walls)")
		v = 3
	}
	if v < 4 {
		if _, err := m.db.Exec(hooksSchema); err != nil {
			return fmt.Errorf("migration 4: %w", err)
		}
		if err := m.markSchema(4); err != nil {
			return err
		}
		m.logf("database migration 4 applied (hooks)")
		v = 4
	}
	if v < 5 {
		if _, err := m.db.Exec(wallRecordsSchema); err != nil {
			return fmt.Errorf("migration 5: %w", err)
		}
		if err := m.markSchema(5); err != nil {
			return err
		}
		m.logf("database migration 5 applied (wall records)")
		v = 5
	}
	if v < 6 {
		if _, err := m.db.Exec(wallBansSchema); err != nil {
			return fmt.Errorf("migration 6: %w", err)
		}
		if err := m.markSchema(6); err != nil {
			return err
		}
		m.logf("database migration 6 applied (wall posting bans)")
		v = 6
	}
	if v < 7 {
		if _, err := m.db.Exec(templateHistorySchema); err != nil {
			return fmt.Errorf("migration 7: %w", err)
		}
		if err := seedTemplateHistory(m); err != nil {
			return fmt.Errorf("migration 7: %w", err)
		}
		if err := m.markSchema(7); err != nil {
			return err
		}
		m.logf("database migration 7 applied (template history)")
		v = 7
	}
	if v < 8 {
		if err := upgradeTemplateHistory(m); err != nil {
			return fmt.Errorf("migration 8: %w", err)
		}
		if err := m.markSchema(8); err != nil {
			return err
		}
		m.logf("database migration 8 applied (template history id)")
		v = 8
	}
	if v < 9 {
		if _, err := m.db.Exec(templateReportsSchema); err != nil {
			return fmt.Errorf("migration 9: %w", err)
		}
		if err := m.markSchema(9); err != nil {
			return err
		}
		m.logf("database migration 9 applied (template reports)")
		v = 9
	}
	if v < 10 {
		if _, err := m.db.Exec(templatePreviewsSchema); err != nil {
			return fmt.Errorf("migration 10: %w", err)
		}
		if err := m.markSchema(10); err != nil {
			return err
		}
		m.logf("database migration 10 applied (template previews)")
		v = 10
	}
	if v < 11 {
		// uploader is the peer who signed the upload. The author column stays a
		// free label and is not this user.
		if err := m.addColumnIfMissing("templates", "uploader", "TEXT NOT NULL DEFAULT ''"); err != nil {
			return fmt.Errorf("migration 11: %w", err)
		}
		if err := m.markSchema(11); err != nil {
			return err
		}
		m.logf("database migration 11 applied (template uploader)")
		v = 11
	}
	if v < 12 {
		// community_public_key is public key material only; never store a secret.
		// Some early or partially recovered databases can have a recorded schema
		// without the base community table. Recreate that empty table before
		// checking the column so an upgrade does not depend on table creation
		// order; existing rows and columns are left untouched.
		if _, err := m.db.Exec(`CREATE TABLE IF NOT EXISTS communities (
			id TEXT PRIMARY KEY,
			creator TEXT,
			created_at INTEGER
		)`); err != nil {
			return fmt.Errorf("migration 12: %w", err)
		}
		if err := m.addColumnIfMissing("communities", "community_public_key", "TEXT NOT NULL DEFAULT ''"); err != nil {
			return fmt.Errorf("migration 12: %w", err)
		}
		if err := m.markSchema(12); err != nil {
			return err
		}
		m.logf("database migration 12 applied (community public key)")
		v = 12
	}
	if v < 13 {
		// Template saves need a version that changes even when two saves happen
		// in the same database second. Preview rows carry the version they were
		// built from so an older builder cannot overwrite a newer swatch.
		if _, err := m.db.Exec(`CREATE TABLE IF NOT EXISTS templates (
			id TEXT PRIMARY KEY, name TEXT, html TEXT, css TEXT, author TEXT,
			preferred_lang TEXT, created_at INTEGER, uploader TEXT NOT NULL DEFAULT ''
		)`); err != nil {
			return fmt.Errorf("migration 13: %w", err)
		}
		if _, err := m.db.Exec(`CREATE TABLE IF NOT EXISTS template_previews (
			template_id TEXT PRIMARY KEY, color TEXT NOT NULL DEFAULT '',
			ink TEXT NOT NULL DEFAULT '', image TEXT NOT NULL DEFAULT '',
			width INTEGER NOT NULL DEFAULT 0, height INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL
		)`); err != nil {
			return fmt.Errorf("migration 13: %w", err)
		}
		if err := m.addColumnIfMissing("templates", "version", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return fmt.Errorf("migration 13: %w", err)
		}
		if err := m.addColumnIfMissing("template_previews", "template_version", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return fmt.Errorf("migration 13: %w", err)
		}
		if err := m.markSchema(13); err != nil {
			return err
		}
		m.logf("database migration 13 applied (template versions)")
		v = 13
	}
	if v < 14 {
		if _, err := m.db.Exec(communityItemsSchema); err != nil {
			return fmt.Errorf("migration 14: %w", err)
		}
		if err := m.markSchema(14); err != nil {
			return err
		}
		m.logf("database migration 14 applied (community items)")
		v = 14
	}
	if v < 15 {
		if _, err := m.db.Exec(communityItemReportsSchema); err != nil {
			return fmt.Errorf("migration 15: %w", err)
		}
		if err := m.markSchema(15); err != nil {
			return err
		}
		m.logf("database migration 15 applied (community item reports)")
		v = 15
	}
	if v < 16 {
		if _, err := m.db.Exec(communityItemResponsesSchema); err != nil {
			return fmt.Errorf("migration 16: %w", err)
		}
		if err := m.markSchema(16); err != nil {
			return err
		}
		m.logf("database migration 16 applied (community item responses)")
		v = 16
	}
	if v < 17 {
		// previous_community_key, secret_generation, rotated_at, rekey_blob,
		// and wall_epoch let a community rotate its secret without changing
		// the frozen identifier. The blob is ciphertext; the secret is never stored.
		if _, err := m.db.Exec(`CREATE TABLE IF NOT EXISTS communities (
			id TEXT PRIMARY KEY,
			creator TEXT,
			created_at INTEGER
		)`); err != nil {
			return fmt.Errorf("migration 17: %w", err)
		}
		columns := []struct {
			column     string
			definition string
		}{
			{"previous_community_key", "TEXT NOT NULL DEFAULT ''"},
			{"secret_generation", "INTEGER NOT NULL DEFAULT 0"},
			{"rotated_at", "INTEGER NOT NULL DEFAULT 0"},
			{"rekey_blob", "BLOB"},
			{"wall_epoch", "INTEGER NOT NULL DEFAULT 0"},
		}
		for _, column := range columns {
			if err := m.addColumnIfMissing("communities", column.column, column.definition); err != nil {
				return fmt.Errorf("migration 17: %w", err)
			}
		}
		if err := m.markSchema(17); err != nil {
			return err
		}
		m.logf("database migration 17 applied (community secret rotation)")
		v = 17
	}
	if v != schemaVersion {
		return fmt.Errorf("database schema %d, this server expects %d", v, schemaVersion)
	}
	if err := m.reconcileSchema(); err != nil {
		return fmt.Errorf("schema reconciliation: %w", err)
	}
	return nil
}

// reconcileSchema repairs objects missing from a database whose recorded
// version already says that they should exist. Version markers alone cannot
// describe an interrupted or hand-recovered database, so the idempotent schema
// statements are checked once more after the numbered upgrades. The caller
// holds the same immediate transaction as the rest of the migration.
func (m *migrationRunner) reconcileSchema() error {
	schemas := []string{
		baseSchema,
		templatesSchema,
		wallsSchema,
		hooksSchema,
		wallRecordsSchema,
		wallBansSchema,
		templateHistorySchema,
		templateReportsSchema,
		templatePreviewsSchema,
		communityItemsSchema,
		communityItemReportsSchema,
		communityItemResponsesSchema,
	}
	for _, schema := range schemas {
		if _, err := m.db.Exec(schema); err != nil {
			return err
		}
	}

	// These are the columns added by migrations 8, 11, 12, and 13. Check the
	// history columns before altering them so a partial migration is backfilled
	// exactly once, even when its version row was already written.
	historyID, err := m.tableHasColumn("template_history", "template_id")
	if err != nil {
		return err
	}
	historyOp, err := m.tableHasColumn("template_history", "op")
	if err != nil {
		return err
	}
	columns := []struct {
		table      string
		column     string
		definition string
	}{
		{"communities", "community_public_key", "TEXT NOT NULL DEFAULT ''"},
		{"communities", "previous_community_key", "TEXT NOT NULL DEFAULT ''"},
		{"communities", "secret_generation", "INTEGER NOT NULL DEFAULT 0"},
		{"communities", "rotated_at", "INTEGER NOT NULL DEFAULT 0"},
		{"communities", "rekey_blob", "BLOB"},
		{"communities", "wall_epoch", "INTEGER NOT NULL DEFAULT 0"},
		{"templates", "uploader", "TEXT NOT NULL DEFAULT ''"},
		{"templates", "version", "INTEGER NOT NULL DEFAULT 0"},
		{"template_previews", "template_version", "INTEGER NOT NULL DEFAULT 0"},
		{"template_history", "template_id", "TEXT NOT NULL DEFAULT ''"},
		{"template_history", "op", "TEXT NOT NULL DEFAULT 'add'"},
	}
	for _, column := range columns {
		if err := m.addColumnIfMissing(column.table, column.column, column.definition); err != nil {
			return err
		}
	}
	if !historyID || !historyOp {
		return backfillTemplateHistory(m)
	}
	return nil
}

// schemaVersion reads the recorded schema version outside a migration.
func (s *Store) schemaVersion() (int, error) {
	return (&migrationRunner{db: s.db}).schemaVersion()
}

// tableHasColumn reports whether a table has a column outside a migration.
func (s *Store) tableHasColumn(table, column string) (bool, error) {
	return (&migrationRunner{db: s.db}).tableHasColumn(table, column)
}

// schemaVersion returns the highest applied migration, or 0 when none is recorded.
func (m *migrationRunner) schemaVersion() (int, error) {
	var v int
	err := m.db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&v)
	return v, err
}

// markSchema records that a migration finished. Another process may have
// completed the same step while this one was checking its columns; the version
// row is then already present and is not an error.
func (m *migrationRunner) markSchema(version int) error {
	_, err := m.db.Exec(`INSERT OR IGNORE INTO schema_migrations (version) VALUES (?)`, version)
	return err
}

// addColumnIfMissing applies one fixed schema alteration and tolerates a
// concurrent process winning the same ALTER TABLE race. The second column
// check distinguishes that harmless race from a real migration failure.
func (m *migrationRunner) addColumnIfMissing(table, column, definition string) error {
	has, err := m.tableHasColumn(table, column)
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	if _, err := m.db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + definition); err != nil {
		has, checkErr := m.tableHasColumn(table, column)
		if checkErr == nil && has {
			return nil
		}
		return err
	}
	return nil
}

// tableHasColumn reports whether a table already has a column.
// The names are fixed schema identifiers, not request input.
func (m *migrationRunner) tableHasColumn(table, column string) (bool, error) {
	rows, err := m.db.Query(`PRAGMA table_info(` + table + `)`)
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
