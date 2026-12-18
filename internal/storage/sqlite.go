// Persists creator identity, bans, the encrypted wall, and workflow-hook
// notices in SQLite. No community secret or file content is stored.
// The wall is an append-only chain of ciphertext records. The older single
// blob is kept and returned as a legacy prefix. A hook notice is short
// plaintext until the moderator's client copies it onto the wall. Only the
// SHA-256 of the hook token is stored, never the token itself.

package storage

import (
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"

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

// Store is the community database.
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
