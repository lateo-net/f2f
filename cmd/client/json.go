package main

import (
	"encoding/json"
	"io"
	"net/http"
)

// decodeJSON reads at most max bytes of JSON from the request body.
// A longer body is refused so a local page cannot make the client buffer without bound.
func decodeJSON(r *http.Request, max int64, dst any) error {
	return json.NewDecoder(io.LimitReader(r.Body, max)).Decode(dst)
}

// communityByID finds a joined community by its identifier.
// The caller holds c.mu.
func (c *Client) communityByID(id string) (CommunityConfig, bool) {
	for _, comm := range c.config.Communities {
		if comm.ID == id {
			return comm, true
		}
	}
	return CommunityConfig{}, false
}

// communityByIDOrName finds a joined community by identifier or display name.
// The caller holds c.mu.
func (c *Client) communityByIDOrName(key string) (CommunityConfig, bool) {
	for _, comm := range c.config.Communities {
		if comm.ID == key || comm.Name == key {
			return comm, true
		}
	}
	return CommunityConfig{}, false
}
