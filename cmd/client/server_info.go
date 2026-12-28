package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	serverInfoCacheTTL = 2 * time.Second
	maxServerInfoBody  = 1 << 20
)

// serverInfoCacheKey identifies the configuration that owns a cached /v1/info
// response. A server or theme change therefore cannot reuse an old snapshot.
type serverInfoCacheKey struct {
	server           string
	configGeneration uint64
	themeGeneration  uint64
}

// serverInfoResult is one bounded /v1/info response.
type serverInfoResult struct {
	status     string
	statusCode int
	header     http.Header
	body       []byte
}

// getServerInfo returns a fresh or recently cached /v1/info response. The
// caller must hold c.serverConfigMu; c.serverInfoMu serializes the HTTP fetch
// and makes concurrent callers share the same response.
func (c *Client) getServerInfo(server string, configGeneration, themeGeneration uint64) (serverInfoResult, error) {
	key := serverInfoCacheKey{
		server:           server,
		configGeneration: configGeneration,
		themeGeneration:  themeGeneration,
	}
	c.serverInfoMu.Lock()
	defer c.serverInfoMu.Unlock()
	if c.serverInfoValid && c.serverInfoKey == key && time.Since(c.serverInfoAt) < serverInfoCacheTTL {
		if c.serverInfoErr != nil {
			return serverInfoResult{}, c.serverInfoErr
		}
		return cloneServerInfoResult(c.serverInfoCached), nil
	}
	fail := func(err error) (serverInfoResult, error) {
		c.serverInfoKey = key
		c.serverInfoAt = time.Now()
		c.serverInfoCached = serverInfoResult{}
		c.serverInfoErr = err
		c.serverInfoValid = true
		return serverInfoResult{}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), serverHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/v1/info", nil)
	if err != nil {
		return fail(err)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fail(err)
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxServerInfoBody+1))
	_ = resp.Body.Close()
	if readErr != nil {
		return fail(readErr)
	}
	if len(body) > maxServerInfoBody {
		return fail(fmt.Errorf("server info too large"))
	}
	result := serverInfoResult{
		status:     resp.Status,
		statusCode: resp.StatusCode,
		header:     resp.Header.Clone(),
		body:       body,
	}
	c.serverInfoKey = key
	c.serverInfoAt = time.Now()
	c.serverInfoCached = cloneServerInfoResult(result)
	c.serverInfoErr = nil
	c.serverInfoValid = true
	return cloneServerInfoResult(result), nil
}

// cloneServerInfoResult prevents a caller from changing the cached response.
func cloneServerInfoResult(in serverInfoResult) serverInfoResult {
	in.body = append([]byte(nil), in.body...)
	if in.header != nil {
		in.header = in.header.Clone()
	}
	return in
}
