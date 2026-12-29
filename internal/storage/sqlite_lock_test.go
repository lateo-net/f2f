package storage

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

// openLockDB opens a database in a directory whose name contains a space,
// so the file URI has to escape the path.
func openLockDB(t *testing.T) *Store {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "dir with space")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(dir, "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// TestFileIndexUpdatedAtReadsTheReceiptTime checks that the receipt time is
// available without loading the blob, and that a missing row is not an error.
func TestFileIndexUpdatedAtReadsTheReceiptTime(t *testing.T) {
	s := openLockDB(t)
	ts, err := s.FileIndexUpdatedAt("c", "p")
	if err != nil || ts != 0 {
		t.Fatalf("missing %d %v", ts, err)
	}
	ok, err := s.PutFileIndex("c", "p", []byte{1, 2, 3}, 4)
	if err != nil || !ok {
		t.Fatalf("put index ok %v err %v", ok, err)
	}
	ts, err = s.FileIndexUpdatedAt("c", "p")
	if err != nil || ts <= 0 {
		t.Fatalf("stored %d %v", ts, err)
	}
}

// TestOpenUsesWALAndBusyTimeout checks the lock settings that keep a long
// index read from failing other writes with SQLITE_BUSY.
func TestOpenUsesWALAndBusyTimeout(t *testing.T) {
	s := openLockDB(t)
	var mode string
	if err := s.db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Fatalf("journal_mode %q", mode)
	}
	var busy int
	if err := s.db.QueryRow(`PRAGMA busy_timeout`).Scan(&busy); err != nil {
		t.Fatal(err)
	}
	if busy != sqliteBusyTimeoutMS {
		t.Fatalf("busy_timeout %d", busy)
	}
}

// TestIndexWriteProceedsDuringRead holds one index blob open and writes
// another. WAL must let that write commit. A rollback journal would keep
// the shared lock and reject the write at once.
func TestIndexWriteProceedsDuringRead(t *testing.T) {
	s := openLockDB(t)
	blob := bytes.Repeat([]byte("x"), 64<<10)
	if _, err := s.PutFileIndex("c", "p1", blob, 4); err != nil {
		t.Fatal(err)
	}
	rows, err := s.db.Query(`SELECT blob FROM file_indexes WHERE community_id = ?`, "c")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal(rows.Err())
	}
	var got []byte
	if err := rows.Scan(&got); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutFileIndex("c", "p2", blob, 4); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.LoadFileIndexes("c")
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 2 {
		t.Fatalf("stored %d indexes", len(loaded))
	}
}

// TestPutFileIndexKeepsTheClientCap checks that simultaneous first uploads
// cannot each observe an empty community and all pass the cap.
func TestPutFileIndexKeepsTheClientCap(t *testing.T) {
	s := openLockDB(t)
	const n = 8
	var accepted atomic.Int32
	var failures atomic.Int32
	var wg sync.WaitGroup
	blob := []byte("index")
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ok, err := s.PutFileIndex("c", string(rune('a'+i)), blob, 1)
			if err != nil {
				failures.Add(1)
				return
			}
			if ok {
				accepted.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if failures.Load() != 0 {
		t.Fatalf("%d writes failed", failures.Load())
	}
	if accepted.Load() != 1 {
		t.Fatalf("accepted %d indexes", accepted.Load())
	}
	loaded, err := s.LoadFileIndexes("c")
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 1 {
		t.Fatalf("loaded %d indexes", len(loaded))
	}
	var peer string
	for id := range loaded {
		peer = id
	}
	ok, err := s.PutFileIndex("c", peer, []byte("replaced"), 1)
	if err != nil || !ok {
		t.Fatalf("replace ok %v err %v", ok, err)
	}
	loaded, err = s.LoadFileIndexes("c")
	if err != nil || len(loaded) != 1 {
		t.Fatalf("after replace stored %d err %v", len(loaded), err)
	}
}

// TestMetricsDatabaseUsesWAL checks that the metrics file shares the lock settings.
func TestMetricsDatabaseUsesWAL(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dir with space")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	m, err := OpenMetrics(filepath.Join(dir, "f2f.metrics"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.db.Close() })
	var mode string
	if err := m.db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Fatalf("journal_mode %q", mode)
	}
}

// TestMetricsDatabaseAddsProcessColumns checks that an older metrics file gains
// the process-usage columns without losing its existing rows.
func TestMetricsDatabaseAddsProcessColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.metrics")
	db, err := openSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE samples (
		ts INTEGER NOT NULL, communities INTEGER, peers INTEGER, auth_failures INTEGER,
		goroutines INTEGER, alloc_mb INTEGER, alert TEXT
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO samples (ts, communities, peers, auth_failures, goroutines, alloc_mb, alert) VALUES (1, 1, 2, 0, 3, 4, '')`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	m, err := OpenMetrics(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	samples, err := m.Since(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 1 || samples[0].Peers != 2 || samples[0].GoRSSKB != -1 {
		t.Fatalf("migrated %#v", samples)
	}
	m.Record(Sample{Communities: 1, Peers: 1, GoRSSKB: 1024, GoCPUPct: 2, WrapProcs: 0, WrapRSSKB: 0, WrapCPUPct: -1})
	samples, err = m.Since(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 2 || samples[1].GoRSSKB != 1024 {
		t.Fatalf("recorded %#v", samples)
	}
}
