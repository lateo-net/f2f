package storage

// Persists creator identity, bans, the encrypted wall, and workflow-hook
// notices in SQLite. No community secret or file content is stored.
// The wall is an append-only chain of ciphertext records. The older single
// blob is kept and returned as a legacy prefix. A hook notice is short
// plaintext until the moderator's client copies it onto the wall. Only the
// SHA-256 of the hook token is stored, never the token itself.

import (
	"database/sql"
	"fmt"
	"log"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"f2f/internal/templates"

	_ "modernc.org/sqlite"
)

// sqliteBusyTimeoutMS is how long one connection waits when another holds the
// write lock. SQLite's own default is 0, which fails at once with SQLITE_BUSY.
// Five seconds covers a large index write. A lock held longer still fails,
// and the caller can retry.
const sqliteBusyTimeoutMS = 5000

// sqlitePoolSize is how many connections this process may keep open.
// WAL allows readers next to the single writer, so a long index read must
// not be forced to be the only connection. The cap stops a request burst
// from opening one connection each.
const sqlitePoolSize = 8

type Store struct {
	db *sql.DB
}

// Open opens (or creates) the community database.
func Open(path string) (*Store, error) {
	db, err := openSQLite(path)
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

// openSQLite opens one database so that a long read does not fail a concurrent
// write. WAL keeps readers off the writer lock, busy_timeout makes the writer
// wait instead of returning SQLITE_BUSY at once, and _txlock=immediate takes
// the write lock at BEGIN. A deferred transaction would read under a shared
// lock and then fail, or deadlock, when it tries to promote that lock.
// An existing database is switched to WAL the first time it is opened.
func openSQLite(path string) (*sql.DB, error) {
	dsn, err := sqliteDSN(path)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(sqlitePoolSize)
	db.SetMaxIdleConns(sqlitePoolSize)
	var mode string
	if err := db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		db.Close()
		return nil, err
	}
	if mode != "wal" {
		db.Close()
		return nil, fmt.Errorf("sqlite journal_mode %q", mode)
	}
	var busy int
	if err := db.QueryRow(`PRAGMA busy_timeout`).Scan(&busy); err != nil {
		db.Close()
		return nil, err
	}
	if busy != sqliteBusyTimeoutMS {
		db.Close()
		return nil, fmt.Errorf("sqlite busy_timeout %d", busy)
	}
	return db, nil
}

// sqliteDSN builds a file URI. A plain path cannot carry the lock settings,
// and a path that contains '?' would be read as a query string.
func sqliteDSN(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("empty database path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	slash := filepath.ToSlash(abs)
	if slash == "" || slash[0] != '/' {
		slash = "/" + slash
	}
	q := url.Values{}
	q.Set("_busy_timeout", fmt.Sprintf("%d", sqliteBusyTimeoutMS))
	q.Set("_journal_mode", "WAL")
	q.Set("_txlock", "immediate")
	u := url.URL{Scheme: "file", Path: slash, RawQuery: q.Encode()}
	return u.String(), nil
}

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

// hookQueueCap is how many notices one community keeps. Older ones are dropped.
const hookQueueCap = 24

// hookBodyCap refuses a notice that is already far past the clipped text.
const hookBodyCap = 4096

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
		if _, err := s.db.Exec(`ALTER TABLE templates ADD COLUMN uploader TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("migration 11: %w", err)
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

// CountFileIndexes returns how many encrypted indexes are stored for a community.
func (s *Store) CountFileIndexes(cid string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM file_indexes WHERE community_id = ?`, cid).Scan(&n)
	return n, err
}

// SaveWall stores the encrypted wall blob for one community.
func (s *Store) SaveWall(cid string, blob []byte) error {
	_, err := s.db.Exec(`INSERT INTO walls (community_id, blob, updated_at) VALUES (?, ?, strftime('%s','now'))
		ON CONFLICT(community_id) DO UPDATE SET blob = excluded.blob, updated_at = excluded.updated_at`, cid, blob)
	return err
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

// DeleteFileIndex removes one peer's encrypted index for a community.
func (s *Store) DeleteFileIndex(cid, peerID string) error {
	_, err := s.db.Exec(`DELETE FROM file_indexes WHERE community_id = ? AND peer_id = ?`, cid, peerID)
	return err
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

// HasFileIndex reports whether this peer already has a stored index.
func (s *Store) HasFileIndex(cid, peerID string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM file_indexes WHERE community_id = ? AND peer_id = ?`, cid, peerID).Scan(&n)
	return n > 0, err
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

// SaveTemplate inserts one theme or replaces its page.
// The author label is kept once it is set. A later save fills it only when
// that label is empty. The user who uploaded the theme is stored separately.
func (s *Store) SaveTemplate(id, name, html, css, author, lang string) error {
	_, err := s.db.Exec(`INSERT INTO templates (id, name, html, css, author, preferred_lang, created_at)
		VALUES (?, ?, ?, ?, ?, ?, strftime('%s','now'))
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, html=excluded.html, css=excluded.css,
			created_at=excluded.created_at,
			author=CASE WHEN templates.author IS NULL OR templates.author = '' THEN excluded.author ELSE templates.author END`,
		id, name, html, css, author, lang)
	return err
}

// NoteTemplateUploader records the peer who signed an upload, once.
// A later upload does not replace that peer. A value that is not a peer id
// is refused, so a display name cannot be stored as the user.
func (s *Store) NoteTemplateUploader(id, peer string) error {
	if !templateUploaderID(peer) {
		return fmt.Errorf("uploader")
	}
	_, err := s.db.Exec(`UPDATE templates SET uploader = ?
		WHERE id = ? AND (uploader IS NULL OR uploader = '')`, peer, id)
	return err
}

// templateUploaderID reports whether peer is a hex peer id.
func templateUploaderID(peer string) bool {
	if len(peer) < 8 || len(peer) > 128 {
		return false
	}
	for _, r := range peer {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}

// ListTemplates returns metadata for all global templates, newest first.
// created_at is the unix time of the last accepted save of that row.
func (s *Store) ListTemplates() ([]map[string]string, error) {
	rows, err := s.db.Query(`SELECT id, name, author, preferred_lang, created_at, uploader FROM templates ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]string
	for rows.Next() {
		var id, name, author, lang, uploader string
		var created int64
		if err := rows.Scan(&id, &name, &author, &lang, &created, &uploader); err != nil {
			continue
		}
		out = append(out, map[string]string{
			"id": id, "name": name, "author": author, "preferred_lang": lang,
			"created_at": strconv.FormatInt(created, 10), "uploader": uploader,
		})
	}
	return out, nil
}

// DeleteTemplate removes one uploaded appearance and its stored preview.
// The caller must refuse a built-in id before calling this.
func (s *Store) DeleteTemplate(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM templates WHERE id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM template_previews WHERE template_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// RenameTemplate stores the capitalized label of a template that is kept.
func (s *Store) RenameTemplate(id, name string) error {
	_, err := s.db.Exec(`UPDATE templates SET name = ? WHERE id = ?`, name, id)
	return err
}

// TemplateExists reports whether a template id is already stored.
func (s *Store) TemplateExists(id string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM templates WHERE id = ?`, id).Scan(&n)
	return n > 0, err
}

// NoteTemplateUpload records one accepted theme upload.
// op is add when id is new, and update when that same id is saved again.
// Only the id, the time, and that word are stored. An older stylesheet is
// deleted by the duplicate cleanup, and this list must not bring it back.
// The upload past TemplateHistoryCap drops the oldest line of that name.
func (s *Store) NoteTemplateUpload(name, id, op string, when int64) error {
	name = templates.CapitalizeName(name)
	if name == "" {
		return nil
	}
	if !templates.ValidTemplateID(id) || !templates.ValidUploadOp(op) {
		return fmt.Errorf("template history: invalid upload")
	}
	if when <= 0 {
		when = time.Now().Unix()
	}
	if _, err := s.db.Exec(`INSERT INTO template_history (name, created_at, template_id, op) VALUES (?, ?, ?, ?)`,
		name, when, id, op); err != nil {
		return err
	}
	return s.trimTemplateHistory(name)
}

// ListTemplateHistory returns uploads, newest first, at most
// TemplateHistoryCap per capitalized name.
// A theme that is stored but missing from the history table still yields
// one add line, so the tooltip is not empty after an upgrade.
func (s *Store) ListTemplateHistory() (map[string][]templates.Upload, error) {
	rows, err := s.db.Query(`SELECT name, template_id, op, created_at FROM template_history ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]templates.Upload{}
	seen := map[string]bool{}
	for rows.Next() {
		var name, id, op string
		var created int64
		if err := rows.Scan(&name, &id, &op, &created); err != nil {
			return nil, err
		}
		name = templates.CapitalizeName(name)
		if name == "" || created <= 0 || !templates.ValidTemplateID(id) {
			continue
		}
		if !templates.ValidUploadOp(op) {
			op = "add"
		}
		seen[id] = true
		if len(out[name]) >= templates.TemplateHistoryCap {
			continue
		}
		out[name] = append(out[name], templates.Upload{ID: id, At: created, Op: op})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.addCurrentTemplates(out, seen); err != nil {
		return nil, err
	}
	for name, list := range out {
		sort.Slice(list, func(i, j int) bool {
			if list[i].At != list[j].At {
				return list[i].At > list[j].At
			}
			return list[i].ID > list[j].ID
		})
		if len(list) > templates.TemplateHistoryCap {
			list = list[:templates.TemplateHistoryCap]
		}
		out[name] = list
	}
	return out, nil
}

// addCurrentTemplates appends one add line for each stored theme that has
// no history row yet. light and dark are skipped.
func (s *Store) addCurrentTemplates(out map[string][]templates.Upload, seen map[string]bool) error {
	rows, err := s.db.Query(`SELECT id, name, created_at FROM templates WHERE id NOT IN ('light', 'dark')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		var created sql.NullInt64
		if err := rows.Scan(&id, &name, &created); err != nil {
			return err
		}
		name = templates.CapitalizeName(name)
		if name == "" || !created.Valid || created.Int64 <= 0 || !templates.ValidTemplateID(id) || seen[id] {
			continue
		}
		seen[id] = true
		out[name] = append(out[name], templates.Upload{ID: id, At: created.Int64, Op: "add"})
	}
	return rows.Err()
}

// seedTemplateHistory copies the current save time of each uploaded theme.
// light and dark are rewritten at every server start, so they are not uploads.
// Names are capitalized so "asimov" and "Asimov" share one history.
func (s *Store) seedTemplateHistory() error {
	rows, err := s.db.Query(`SELECT name, created_at FROM templates WHERE id NOT IN ('light', 'dark')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type stamp struct {
		name string
		at   int64
	}
	var items []stamp
	for rows.Next() {
		var name string
		var created sql.NullInt64
		if err := rows.Scan(&name, &created); err != nil {
			return err
		}
		name = templates.CapitalizeName(name)
		if name == "" || !created.Valid || created.Int64 <= 0 {
			continue
		}
		items = append(items, stamp{name, created.Int64})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, it := range items {
		key := it.name + "\x00" + strconv.FormatInt(it.at, 10)
		if seen[key] {
			continue
		}
		seen[key] = true
		// A retry of this migration must not record the same save twice.
		if _, err := s.db.Exec(`INSERT INTO template_history (name, created_at)
			SELECT ?, ? WHERE NOT EXISTS (
				SELECT 1 FROM template_history WHERE name = ? AND created_at = ?
			)`, it.name, it.at, it.name, it.at); err != nil {
			return err
		}
	}
	names := map[string]bool{}
	for _, it := range items {
		if names[it.name] {
			continue
		}
		names[it.name] = true
		if err := s.trimTemplateHistory(it.name); err != nil {
			return err
		}
	}
	return nil
}

// upgradeTemplateHistory adds the template id and the add/update word to a
// history table created before those columns existed, then fills them from
// the themes already stored.
func (s *Store) upgradeTemplateHistory() error {
	has, err := s.tableHasColumn("template_history", "template_id")
	if err != nil {
		return err
	}
	if !has {
		if _, err := s.db.Exec(`ALTER TABLE template_history ADD COLUMN template_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
		if _, err := s.db.Exec(`ALTER TABLE template_history ADD COLUMN op TEXT NOT NULL DEFAULT 'add'`); err != nil {
			return err
		}
	}
	return s.backfillTemplateHistory()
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

// backfillTemplateHistory copies the current theme id onto history rows that
// only had a time, matching the name and that time. A stored theme with no
// history row gets one add line.
func (s *Store) backfillTemplateHistory() error {
	type theme struct {
		id   string
		name string
		at   int64
	}
	rows, err := s.db.Query(`SELECT id, name, created_at FROM templates WHERE id NOT IN ('light', 'dark')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var themes []theme
	byStamp := map[string]string{}
	for rows.Next() {
		var id, name string
		var created sql.NullInt64
		if err := rows.Scan(&id, &name, &created); err != nil {
			return err
		}
		name = templates.CapitalizeName(name)
		if name == "" || !created.Valid || created.Int64 <= 0 || !templates.ValidTemplateID(id) {
			continue
		}
		themes = append(themes, theme{id, name, created.Int64})
		byStamp[name+"\x00"+strconv.FormatInt(created.Int64, 10)] = id
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	hist, err := s.db.Query(`SELECT id, name, template_id, created_at FROM template_history`)
	if err != nil {
		return err
	}
	type fill struct {
		rowID int64
		id    string
	}
	var fills []fill
	known := map[string]bool{}
	for hist.Next() {
		var rowID int64
		var name, templateID string
		var created int64
		if err := hist.Scan(&rowID, &name, &templateID, &created); err != nil {
			hist.Close()
			return err
		}
		if templates.ValidTemplateID(templateID) {
			known[templateID] = true
			continue
		}
		name = templates.CapitalizeName(name)
		id := byStamp[name+"\x00"+strconv.FormatInt(created, 10)]
		if !templates.ValidTemplateID(id) {
			continue
		}
		fills = append(fills, fill{rowID, id})
		known[id] = true
	}
	err = hist.Err()
	hist.Close()
	if err != nil {
		return err
	}
	for _, f := range fills {
		if _, err := s.db.Exec(`UPDATE template_history SET template_id = ?, op = 'add' WHERE id = ?`, f.id, f.rowID); err != nil {
			return err
		}
	}
	names := map[string]bool{}
	for _, t := range themes {
		names[t.name] = true
		if known[t.id] {
			continue
		}
		if _, err := s.db.Exec(`INSERT INTO template_history (name, created_at, template_id, op) VALUES (?, ?, ?, 'add')`,
			t.name, t.at, t.id); err != nil {
			return err
		}
	}
	for name := range names {
		if err := s.trimTemplateHistory(name); err != nil {
			return err
		}
	}
	return nil
}

// trimTemplateHistory keeps the newest TemplateHistoryCap times of one name.
func (s *Store) trimTemplateHistory(name string) error {
	_, err := s.db.Exec(`DELETE FROM template_history WHERE name = ? AND id NOT IN (
		SELECT id FROM template_history WHERE name = ? ORDER BY created_at DESC, id DESC LIMIT ?
	)`, name, name, templates.TemplateHistoryCap)
	return err
}

func (s *Store) GetTemplate(id string) (name, html, css, lang string, err error) {
	err = s.db.QueryRow(`SELECT name, html, css, preferred_lang FROM templates WHERE id = ?`, id).
		Scan(&name, &html, &css, &lang)
	return
}

// Ping checks that the database still answers.
func (s *Store) Ping() error {
	if s == nil || s.db == nil {
		return fmt.Errorf("base fermée")
	}
	return s.db.Ping()
}

// Close closes the database.
func (s *Store) Close() error {
	return s.db.Close()
}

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
	cid, err = s.HookCommunity(tokenHash)
	if cid == "" || err != nil {
		return "", false, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", false, err
	}
	if _, err := tx.Exec(`INSERT INTO hook_events (community_id, body, created_at) VALUES (?, ?, strftime('%s','now'))`, cid, body); err != nil {
		tx.Rollback()
		return "", false, err
	}
	// OFFSET skips the newest rows, so this deletes only the overflow.
	if _, err := tx.Exec(`DELETE FROM hook_events WHERE id IN (
		SELECT id FROM hook_events WHERE community_id = ? ORDER BY id DESC LIMIT -1 OFFSET ?
	)`, cid, hookQueueCap); err != nil {
		tx.Rollback()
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
