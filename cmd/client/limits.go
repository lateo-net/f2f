package main

import "encoding/base64"

// Client download caps used when the server does not publish its limits.
// An older server keeps these bounds. A published limit replaces them,
// within the same range the server itself accepts.
const (
	clientIndexBodyDefault int64 = 64 << 20
	clientWallPageDefault  int64 = 8 << 20
	clientWallPagesDefault       = 32

	clientIndexBodyCeiling int64 = 256 << 20
	clientIndexJSONMargin  int64 = 64 << 10
	clientWallJSONMargin   int64 = 64 << 10

	clientMinIndexBytes      = 1024 << 10
	clientMaxIndexBytes      = 65536 << 10
	clientMinWallRecordBytes = 256 << 10
	clientMaxWallRecordBytes = 2048 << 10
	clientMinWallChainBytes  = 2048 << 10
	clientMaxWallChainBytes  = 262144 << 10
	clientMinWallRecords     = 128
	clientMaxWallRecords     = 16384
	clientMaxClientsCeiling  = 4096
)

// serverSizeInfo is the size block of GET /v1/info. A zero field is absent.
type serverSizeInfo struct {
	MaxIndexBytes      int64 `json:"max_index_bytes"`
	MaxWallRecordBytes int   `json:"max_wall_record_bytes"`
	MaxWallChainBytes  int64 `json:"max_wall_chain_bytes"`
	MaxWallRecords     int   `json:"max_wall_records"`
	MaxClients         int   `json:"max_clients"`
}

// noteServerLimits stores the limits published by GET /v1/info.
// A missing field leaves the previous value. An out-of-range field is ignored.
func (c *Client) noteServerLimits(info serverSizeInfo) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if info.MaxIndexBytes >= clientMinIndexBytes && info.MaxIndexBytes <= clientMaxIndexBytes {
		c.maxIndexBytes = info.MaxIndexBytes
	}
	if info.MaxWallRecordBytes >= clientMinWallRecordBytes && info.MaxWallRecordBytes <= clientMaxWallRecordBytes {
		c.maxWallRecordBytes = info.MaxWallRecordBytes
	}
	if info.MaxWallChainBytes >= clientMinWallChainBytes && info.MaxWallChainBytes <= clientMaxWallChainBytes {
		c.maxWallChainBytes = info.MaxWallChainBytes
	}
	if info.MaxWallRecords >= clientMinWallRecords && info.MaxWallRecords <= clientMaxWallRecords && info.MaxWallRecords%8 == 0 {
		c.maxWallRecords = info.MaxWallRecords
	}
	if info.MaxClients > 0 && info.MaxClients <= clientMaxClientsCeiling {
		c.maxClients = info.MaxClients
	}
}

// publishedIndexLimit is the server index blob cap, or 0 when none was published.
func (c *Client) publishedIndexLimit() int64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.maxIndexBytes
}

// publishedWallRecordLimit is the server wall record cap, or 0 when none was published.
func (c *Client) publishedWallRecordLimit() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.maxWallRecordBytes
}

// indexDownloadLimit is how many bytes of GET /v1/index this client will buffer.
// Without a published limit the previous 64 MiB cap stays. A published limit
// covers the community's blobs, and never more than the client ceiling, except
// that one published blob still fits.
func (c *Client) indexDownloadLimit() int64 {
	c.mu.RLock()
	blob := c.maxIndexBytes
	clients := c.maxClients
	c.mu.RUnlock()
	if blob <= 0 {
		return clientIndexBodyDefault
	}
	if clients <= 0 {
		clients = 32
	}
	one := int64(base64.StdEncoding.EncodedLen(int(blob))) + clientIndexJSONMargin
	limit := one
	if clients > 1 && one > 0 && int64(clients) <= (1<<62)/one {
		limit = one * int64(clients)
	}
	if limit > clientIndexBodyCeiling {
		limit = clientIndexBodyCeiling
	}
	if limit < one {
		limit = one
	}
	return limit
}

// wallFetchPlan is how far one wall download may go.
type wallFetchPlan struct {
	pages     int
	pageBytes int64
	records   int
	chain     int64
}

// wallFetchPlan returns the page count and read caps for GET /v1/wall.
// An older server keeps 32 pages of 8 MiB. A published record count sizes
// the page loop, and a published chain sizes each page read.
func (c *Client) wallFetchPlan() wallFetchPlan {
	c.mu.RLock()
	records := c.maxWallRecords
	record := c.maxWallRecordBytes
	chain := c.maxWallChainBytes
	c.mu.RUnlock()
	plan := wallFetchPlan{
		pages:     clientWallPagesDefault,
		pageBytes: clientWallPageDefault,
		records:   4096,
		chain:     48 << 20,
	}
	if records > 0 {
		plan.records = records
		plan.pages = (records + wallServerPage - 1) / wallServerPage
		if plan.pages < 1 {
			plan.pages = 1
		}
	}
	if chain > 0 {
		plan.chain = chain
	}
	if record > 0 && chain > 0 {
		pageRaw := int64(wallServerPage) * int64(record)
		if pageRaw > chain {
			pageRaw = chain
		}
		plan.pageBytes = int64(base64.StdEncoding.EncodedLen(int(pageRaw))) + clientWallJSONMargin
	} else if chain > 0 {
		plan.pageBytes = int64(base64.StdEncoding.EncodedLen(int(chain))) + clientWallJSONMargin
	}
	return plan
}
