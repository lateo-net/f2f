//go:build linux

package main

import (
	"encoding/base64"
	"log"
)

// Size limits an administrator may set. Values are kibibytes, except the
// wall record count. A missing or zero key keeps the default. A value
// outside the range is logged and replaced by the default.
const (
	defaultMaxIndexKiB      = 32768
	defaultMaxWallRecordKiB = 768
	defaultMaxWallChainKiB  = 49152
	defaultMaxWallRecords   = 4096

	minMaxIndexKiB      = 1024
	maxMaxIndexKiB      = 65536
	minMaxWallRecordKiB = 256
	maxMaxWallRecordKiB = 2048
	minMaxWallChainKiB  = 2048
	maxMaxWallChainKiB  = 262144
	minMaxWallRecords   = 128
	maxMaxWallRecords   = 16384

	// wallRequestMargin covers the JSON fields around one base64 wall record.
	wallRequestMargin int64 = 16 << 10
	// wallReadBurstMargin is the extra GET /v1/wall tokens above one full chain download.
	wallReadBurstMargin = 8
	// wallFetchLogDownloads is how many full chain downloads in one minute
	// stay a normal reload. The client syncs about once a minute and reads
	// the chain again after a local post.
	wallFetchLogDownloads = 2
)

// kibibytes turns a KiB count into bytes.
func kibibytes(n int) int {
	return n << 10
}

// wallRequestCap is the POST /v1/wall body limit for one record of recordBytes.
// Base64 expands the ciphertext, and the margin covers the other JSON fields.
func wallRequestCap(recordBytes int) int64 {
	if recordBytes < 0 {
		recordBytes = 0
	}
	return int64(base64.StdEncoding.EncodedLen(recordBytes)) + wallRequestMargin
}

// normalizeSizeKiB keeps value inside min..max. Zero means the key was omitted.
func normalizeSizeKiB(name string, value, def, min, max int) int {
	if value == 0 {
		return def
	}
	if value < min || value > max {
		log.Printf("%s %d ignored: use %d to %d", name, value, min, max)
		return def
	}
	return value
}

// normalizeWallRecords keeps a multiple of 8 inside the allowed range.
// Zero means the key was omitted.
func normalizeWallRecords(value int) int {
	if value == 0 {
		return defaultMaxWallRecords
	}
	if value < minMaxWallRecords || value > maxMaxWallRecords || value%8 != 0 {
		log.Printf("max_wall_records %d ignored: use a multiple of 8 from %d to %d", value, minMaxWallRecords, maxMaxWallRecords)
		return defaultMaxWallRecords
	}
	return value
}

// normalizeSizeLimits fills omitted size keys and replaces values outside
// the allowed range. The wall chain must be at least one wall record.
func normalizeSizeLimits(cfg *Config) {
	cfg.MaxIndexKiB = normalizeSizeKiB("max_index_kib", cfg.MaxIndexKiB, defaultMaxIndexKiB, minMaxIndexKiB, maxMaxIndexKiB)
	cfg.MaxWallRecordKiB = normalizeSizeKiB("max_wall_record_kib", cfg.MaxWallRecordKiB, defaultMaxWallRecordKiB, minMaxWallRecordKiB, maxMaxWallRecordKiB)
	cfg.MaxWallChainKiB = normalizeSizeKiB("max_wall_chain_kib", cfg.MaxWallChainKiB, defaultMaxWallChainKiB, minMaxWallChainKiB, maxMaxWallChainKiB)
	cfg.MaxWallRecords = normalizeWallRecords(cfg.MaxWallRecords)
	if kibibytes(cfg.MaxWallChainKiB) < kibibytes(cfg.MaxWallRecordKiB) {
		log.Printf("max_wall_chain_kib %d ignored: the chain must hold one record of %d KiB", cfg.MaxWallChainKiB, cfg.MaxWallRecordKiB)
		cfg.MaxWallChainKiB = defaultMaxWallChainKiB
	}
}

// indexBlobLimit is the largest encrypted index this process stores.
// A zero field keeps the default, so a test server built without startup
// still refuses an oversized blob.
func (s *Server) indexBlobLimit() int {
	if s != nil && s.maxIndexBlob > 0 {
		return s.maxIndexBlob
	}
	return kibibytes(defaultMaxIndexKiB)
}

// wallRecordLimit is the largest decoded wall record this process stores.
func (s *Server) wallRecordLimit() int {
	if s != nil && s.maxWallRecord > 0 {
		return s.maxWallRecord
	}
	return kibibytes(defaultMaxWallRecordKiB)
}

// wallChainLimit is the largest stored wall chain, in bytes.
func (s *Server) wallChainLimit() int64 {
	if s != nil && s.maxWallChain > 0 {
		return s.maxWallChain
	}
	return int64(kibibytes(defaultMaxWallChainKiB))
}

// wallCountLimit is how many wall records one community may keep.
func (s *Server) wallCountLimit() int {
	if s != nil && s.maxWallCount > 0 {
		return s.maxWallCount
	}
	return defaultMaxWallRecords
}

// wallReadBurst is how many GET /v1/wall reads one address may make at once.
// It covers every page of records, plus wallReadBurstMargin.
func wallReadBurst(records int) int {
	if records <= 0 {
		records = defaultMaxWallRecords
	}
	pages := (records + wallPageMax - 1) / wallPageMax
	if pages < 1 {
		pages = 1
	}
	return pages + wallReadBurstMargin
}

// wallReadBurst is the GET /v1/wall burst for this process.
// It follows the configured max_wall_records, so the admin does not set it.
func (s *Server) wallReadBurst() int {
	return wallReadBurst(s.wallCountLimit())
}

// wallFetchLimit is how many wall page reads of one community from one
// address fit in a minute before the log calls it spam. It covers two full
// downloads of max_wall_records, plus the same margin as the read burst.
func wallFetchLimit(records int) int {
	if records <= 0 {
		records = defaultMaxWallRecords
	}
	pages := (records + wallPageMax - 1) / wallPageMax
	if pages < 1 {
		pages = 1
	}
	return pages*wallFetchLogDownloads + wallReadBurstMargin
}

// wallFetchLimit is the wall-reload log threshold for this process.
func (s *Server) wallFetchLimit() int {
	return wallFetchLimit(s.wallCountLimit())
}

// wallRequestLimit is the POST /v1/wall body cap. It follows the record
// size unless a test set an explicit request cap.
func (s *Server) wallRequestLimit() int64 {
	if s != nil && s.maxWallRequest > 0 {
		return s.maxWallRequest
	}
	return wallRequestCap(s.wallRecordLimit())
}

// applySizeLimits copies the normalized configuration onto the server.
func (s *Server) applySizeLimits(cfg Config) {
	s.maxIndexBlob = kibibytes(cfg.MaxIndexKiB)
	s.maxWallRecord = kibibytes(cfg.MaxWallRecordKiB)
	s.maxWallChain = int64(kibibytes(cfg.MaxWallChainKiB))
	s.maxWallCount = cfg.MaxWallRecords
	s.maxWallRequest = wallRequestCap(s.maxWallRecord)
}
