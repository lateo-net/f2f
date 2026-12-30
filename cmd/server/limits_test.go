//go:build linux

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"f2f/internal/protocol"
)

// TestOmittedSizeLimitsUseTheDefaults checks that a missing key keeps the
// rounded defaults, including the 768 KiB wall record.
func TestOmittedSizeLimitsUseTheDefaults(t *testing.T) {
	cfg := loadConfig("")
	if cfg.MaxIndexKiB != defaultMaxIndexKiB || cfg.MaxWallRecordKiB != 768 || cfg.MaxWallChainKiB != defaultMaxWallChainKiB || cfg.MaxWallRecords != defaultMaxWallRecords {
		t.Fatalf("defaults %+v", cfg)
	}
	path := filepath.Join(t.TempDir(), "server.json")
	if err := os.WriteFile(path, []byte(`{"listen":":8080"}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg = loadConfig(path)
	if cfg.MaxWallRecordKiB != 768 || cfg.MaxIndexKiB != 32768 {
		t.Fatalf("omitted keys %+v", cfg)
	}
}

// TestInvalidSizeLimitsFallBack checks that an out-of-range value is replaced
// by the default instead of being applied.
func TestInvalidSizeLimitsFallBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.json")
	body := []byte(`{"max_index_kib":16,"max_wall_record_kib":64,"max_wall_chain_kib":8,"max_wall_records":100}`)
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := loadConfig(path)
	if cfg.MaxIndexKiB != defaultMaxIndexKiB || cfg.MaxWallRecordKiB != defaultMaxWallRecordKiB || cfg.MaxWallChainKiB != defaultMaxWallChainKiB || cfg.MaxWallRecords != defaultMaxWallRecords {
		t.Fatalf("invalid limits kept: %+v", cfg)
	}
}

// TestConfiguredSizeLimitsAreKept checks that an in-range administrator value
// is the one the process uses.
func TestConfiguredSizeLimitsAreKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.json")
	body := []byte(`{"max_index_kib":2048,"max_wall_record_kib":512,"max_wall_chain_kib":4096,"max_wall_records":256}`)
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := loadConfig(path)
	if cfg.MaxIndexKiB != 2048 || cfg.MaxWallRecordKiB != 512 || cfg.MaxWallChainKiB != 4096 || cfg.MaxWallRecords != 256 {
		t.Fatalf("configured limits %+v", cfg)
	}
}

// TestWallRequestCapCoversA768KiBRecord checks that the HTTP body limit is
// larger than the base64 form of the default record. 768 KiB encodes to 1 MiB.
func TestWallRequestCapCoversA768KiBRecord(t *testing.T) {
	record := kibibytes(defaultMaxWallRecordKiB)
	cap := wallRequestCap(record)
	if cap <= 1<<20 {
		t.Fatalf("wall request cap %d does not cover a 768 KiB record", cap)
	}
	s := &Server{}
	s.applySizeLimits(loadConfig(""))
	if s.wallRecordLimit() != record || s.wallRequestLimit() != cap {
		t.Fatalf("applied record %d request %d", s.wallRecordLimit(), s.wallRequestLimit())
	}
}

// TestServerInfoPublishesSizeLimits checks that a public probe receives the
// effective caps in bytes, including max_clients.
func TestServerInfoPublishesSizeLimits(t *testing.T) {
	s := &Server{}
	s.applySizeLimits(loadConfig(""))
	rec := httptest.NewRecorder()
	s.handleServerInfo(rec, httptest.NewRequest(http.MethodGet, "/v1/info", nil))
	var info struct {
		MaxClients         int   `json:"max_clients"`
		MaxIndexBytes      int   `json:"max_index_bytes"`
		MaxWallRecordBytes int   `json:"max_wall_record_bytes"`
		MaxWallChainBytes  int64 `json:"max_wall_chain_bytes"`
		MaxWallRecords     int   `json:"max_wall_records"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.MaxClients != defaultMaxClients || info.MaxIndexBytes != 32<<20 || info.MaxWallRecordBytes != 768<<10 || info.MaxWallChainBytes != 48<<20 || info.MaxWallRecords != 4096 {
		t.Fatalf("published limits %+v", info)
	}
}

// TestServerInfoPublishesVersionAndCompat checks that a public probe receives
// the server build and the direct-link compatibility number.
func TestServerInfoPublishesVersionAndCompat(t *testing.T) {
	s, _ := wallChainFixture(t)
	rec := httptest.NewRecorder()
	s.handleServerInfo(rec, httptest.NewRequest(http.MethodGet, "/v1/info", nil))
	var info struct {
		Version string `json:"version"`
		Compat  int    `json:"compat"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Version == "" || info.Compat != protocol.Compat {
		t.Fatalf("server claim %+v", info)
	}
}

// TestWallReadBurstFollowsRecordCount checks that the GET burst covers one
// full chain download, including the default of 4096 records.
func TestWallReadBurstFollowsRecordCount(t *testing.T) {
	if wallReadBurst(defaultMaxWallRecords) != 40 || wallReadBurst(maxMaxWallRecords) != 136 || wallReadBurst(minMaxWallRecords) != 9 {
		t.Fatalf("burst default %d max %d min %d", wallReadBurst(defaultMaxWallRecords), wallReadBurst(maxMaxWallRecords), wallReadBurst(minMaxWallRecords))
	}
	s := &Server{}
	if s.wallReadBurst() != 40 {
		t.Fatalf("zero server burst %d", s.wallReadBurst())
	}
	s.maxWallCount = maxMaxWallRecords
	if s.wallReadBurst() != 136 {
		t.Fatalf("raised burst %d", s.wallReadBurst())
	}
}

// TestDefaultWallReadBurstAllowsOneFullChain checks that the default burst
// accepts forty reads from one address and refuses the next one.
func TestDefaultWallReadBurstAllowsOneFullChain(t *testing.T) {
	s := &Server{}
	for i := 0; i < 40; i++ {
		if !s.allowWallRead("192.0.2.9") {
			t.Fatalf("read %d refused", i+1)
		}
	}
	if s.allowWallRead("192.0.2.9") {
		t.Fatal("read past the default burst was accepted")
	}
}

// TestWallFetchLimitFollowsRecordCount checks that the reload log threshold
// covers two full chain downloads, so one normal download is not spam.
func TestWallFetchLimitFollowsRecordCount(t *testing.T) {
	if wallFetchLimit(defaultMaxWallRecords) != 72 || wallFetchLimit(maxMaxWallRecords) != 264 || wallFetchLimit(minMaxWallRecords) != 10 {
		t.Fatalf("limit default %d max %d min %d", wallFetchLimit(defaultMaxWallRecords), wallFetchLimit(maxMaxWallRecords), wallFetchLimit(minMaxWallRecords))
	}
	pages := defaultMaxWallRecords / wallPageMax
	if wallFetchLimit(defaultMaxWallRecords) < pages {
		t.Fatal("one full default download would be logged as spam")
	}
}
