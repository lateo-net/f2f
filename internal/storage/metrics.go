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

// Sample is one stored metrics row. Process fields are -1 when the operating
// system did not provide a reading. CPU percent is -1 on the first sample of a
// process lifetime, before a previous tick count exists.
type Sample struct {
	TS           int64
	Communities  int
	Peers        int
	AuthFailures int
	Goroutines   int
	AllocMB      int
	GoRSSKB      int
	GoCPUPct     int
	WrapProcs    int
	WrapRSSKB    int
	WrapCPUPct   int
	Alert        string
}

// metricsColumns are added to databases created before process readings existed.
var metricsColumns = []string{
	"go_rss_kb INTEGER",
	"go_cpu_pct INTEGER",
	"wrap_procs INTEGER",
	"wrap_rss_kb INTEGER",
	"wrap_cpu_pct INTEGER",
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
				err = ensureMetricsColumns(db)
			}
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

// ensureMetricsColumns adds process-usage columns to an older metrics file.
// Existing rows keep NULL in those columns until the next sample.
func ensureMetricsColumns(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(samples)`)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		have[name] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, col := range metricsColumns {
		name := col
		if i := len(col); i > 0 {
			for j, r := range col {
				if r == ' ' {
					name = col[:j]
					break
				}
			}
		}
		if have[name] {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE samples ADD COLUMN ` + col); err != nil {
			return err
		}
	}
	return nil
}

// Record stores one metrics sample.
func (m *MetricsStore) Record(sample Sample) {
	if m == nil || m.db == nil {
		return
	}
	if sample.TS == 0 {
		sample.TS = time.Now().Unix()
	}
	_, err := m.db.Exec(
		`INSERT INTO samples (
			ts, communities, peers, auth_failures, goroutines, alloc_mb,
			go_rss_kb, go_cpu_pct, wrap_procs, wrap_rss_kb, wrap_cpu_pct, alert
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sample.TS, sample.Communities, sample.Peers, sample.AuthFailures, sample.Goroutines, sample.AllocMB,
		sample.GoRSSKB, sample.GoCPUPct, sample.WrapProcs, sample.WrapRSSKB, sample.WrapCPUPct, sample.Alert,
	)
	if err != nil {
		log.Printf("metrics record: %v", err)
	}
}

// Recent returns the last n samples (newest first).
func (m *MetricsStore) Recent(n int) ([]map[string]any, error) {
	samples, err := m.recentSamples(n)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(samples))
	for _, sample := range samples {
		out = append(out, sampleMap(sample))
	}
	return out, nil
}

// Since returns samples newer than the given unix time, oldest first.
func (m *MetricsStore) Since(since int64) ([]Sample, error) {
	if m == nil || m.db == nil {
		return nil, nil
	}
	rows, err := m.db.Query(
		`SELECT ts, communities, peers, auth_failures, goroutines, alloc_mb,
			go_rss_kb, go_cpu_pct, wrap_procs, wrap_rss_kb, wrap_cpu_pct, alert
		 FROM samples WHERE ts > ? ORDER BY ts ASC`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSamples(rows)
}

// recentSamples returns the last n samples, newest first.
func (m *MetricsStore) recentSamples(n int) ([]Sample, error) {
	if m == nil || m.db == nil {
		return nil, nil
	}
	rows, err := m.db.Query(
		`SELECT ts, communities, peers, auth_failures, goroutines, alloc_mb,
			go_rss_kb, go_cpu_pct, wrap_procs, wrap_rss_kb, wrap_cpu_pct, alert
		 FROM samples ORDER BY ts DESC LIMIT ?`, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSamples(rows)
}

// scanSamples reads process columns that older rows may still store as NULL.
func scanSamples(rows *sql.Rows) ([]Sample, error) {
	var out []Sample
	for rows.Next() {
		var sample Sample
		var goRSS, goCPU, wrapProcs, wrapRSS, wrapCPU sql.NullInt64
		var alert sql.NullString
		if err := rows.Scan(
			&sample.TS, &sample.Communities, &sample.Peers, &sample.AuthFailures, &sample.Goroutines, &sample.AllocMB,
			&goRSS, &goCPU, &wrapProcs, &wrapRSS, &wrapCPU, &alert,
		); err != nil {
			return nil, err
		}
		sample.GoRSSKB = nullMetric(goRSS)
		sample.GoCPUPct = nullMetric(goCPU)
		sample.WrapProcs = nullMetric(wrapProcs)
		sample.WrapRSSKB = nullMetric(wrapRSS)
		sample.WrapCPUPct = nullMetric(wrapCPU)
		sample.Alert = alert.String
		out = append(out, sample)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// nullMetric turns a missing process reading into -1.
func nullMetric(v sql.NullInt64) int {
	if !v.Valid {
		return -1
	}
	return int(v.Int64)
}

// sampleMap keeps the JSON shape used by GET /v1/metrics.
func sampleMap(sample Sample) map[string]any {
	return map[string]any{
		"ts": sample.TS, "communities": sample.Communities, "peers": sample.Peers,
		"auth_failures": sample.AuthFailures, "goroutines": sample.Goroutines, "alloc_mb": sample.AllocMB,
		"go_rss_kb": sample.GoRSSKB, "go_cpu_pct": sample.GoCPUPct,
		"wrap_procs": sample.WrapProcs, "wrap_rss_kb": sample.WrapRSSKB, "wrap_cpu_pct": sample.WrapCPUPct,
		"alert": sample.Alert,
	}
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

// Close releases the metrics database. A nil store is already closed.
func (m *MetricsStore) Close() error {
	if m == nil || m.db == nil {
		return nil
	}
	return m.db.Close()
}
