package storage

import (
	"database/sql"
	"log"
	"time"

	_ "modernc.org/sqlite"
)

// MetricsStore holds time-series data separately from community data.
type MetricsStore struct {
	db *sql.DB
}

// OpenMetrics opens the separate metrics database.
// It uses the same lock settings and bounded busy retries as the community
// database: a metrics insert must not fail because another initialization holds
// the write lock. IF NOT EXISTS makes a retry after a partial DDL safe.
func OpenMetrics(path string) (*MetricsStore, error) {
	const attempts = 4
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		db, err := openSQLite(path)
		if err == nil {
			_, err = db.Exec(`
				CREATE TABLE IF NOT EXISTS samples (
					ts INTEGER NOT NULL,
					communities INTEGER,
					peers INTEGER,
					auth_failures INTEGER,
					goroutines INTEGER,
					alloc_mb INTEGER,
					alert TEXT
				);
				CREATE INDEX IF NOT EXISTS idx_samples_ts ON samples(ts);
			`)
			if err == nil {
				return &MetricsStore{db: db}, nil
			}
			db.Close()
		}
		lastErr = err
		if !isSQLiteBusy(err) || attempt == attempts-1 {
			return nil, lastErr
		}
		time.Sleep(time.Duration(attempt+1) * 50 * time.Millisecond)
	}
	return nil, lastErr
}

// Record stores one metrics sample.
func (m *MetricsStore) Record(communities, peers, authFailures, goroutines, allocMB int, alert string) {
	if m == nil || m.db == nil {
		return
	}
	_, err := m.db.Exec(
		`INSERT INTO samples (ts, communities, peers, auth_failures, goroutines, alloc_mb, alert)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		time.Now().Unix(), communities, peers, authFailures, goroutines, allocMB, alert,
	)
	if err != nil {
		log.Printf("metrics record: %v", err)
	}
}

// Recent returns the last n samples (newest first).
func (m *MetricsStore) Recent(n int) ([]map[string]any, error) {
	if m == nil || m.db == nil {
		return nil, nil
	}
	rows, err := m.db.Query(
		`SELECT ts, communities, peers, auth_failures, goroutines, alloc_mb, alert
		 FROM samples ORDER BY ts DESC LIMIT ?`, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var ts int64
		var comm, peers, fails, gr, alloc int
		var alert string
		if err := rows.Scan(&ts, &comm, &peers, &fails, &gr, &alloc, &alert); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"ts": ts, "communities": comm, "peers": peers,
			"auth_failures": fails, "goroutines": gr, "alloc_mb": alloc, "alert": alert,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// Anomalies returns samples with auth_failures >= threshold in the last hours.
func (m *MetricsStore) Anomalies(hours, threshold int) ([]map[string]any, error) {
	if m == nil || m.db == nil {
		return nil, nil
	}
	since := time.Now().Unix() - int64(hours*3600)
	rows, err := m.db.Query(
		`SELECT ts, communities, peers, auth_failures, alert
		 FROM samples WHERE ts > ? AND auth_failures >= ? ORDER BY ts DESC`,
		since, threshold)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var ts int64
		var comm, peers, fails int
		var alert string
		if err := rows.Scan(&ts, &comm, &peers, &fails, &alert); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"ts": ts, "communities": comm, "peers": peers,
			"auth_failures": fails, "alert": alert,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// PurgeOlderThan deletes samples older than the given number of days.
func (m *MetricsStore) PurgeOlderThan(days int) (int64, error) {
	if m == nil || m.db == nil || days <= 0 {
		return 0, nil
	}
	cutoff := time.Now().Unix() - int64(days*86400)
	res, err := m.db.Exec(`DELETE FROM samples WHERE ts < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return n, nil
}

func (m *MetricsStore) Close() error {
	if m == nil || m.db == nil {
		return nil
	}
	return m.db.Close()
}
