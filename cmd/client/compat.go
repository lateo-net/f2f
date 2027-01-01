package main

import (
	"strconv"
	"strings"

	"f2f/internal/protocol"
	"f2f/internal/version"
)

// noteServerClaim records the version and compatibility number from GET /v1/info.
// An omitted number means an older server: the connection banner then says so.
// A published number that differs from this client is incompatible as well.
// A git version difference alone is not enough.
func (c *Client) noteServerClaim(versionText string, compat *int) {
	_, n, known := peerClaim(versionText, compat)
	bad := !known || n != protocol.Compat
	c.mu.Lock()
	c.serverCompatBad = bad
	c.mu.Unlock()
	if versionText != "" {
		c.noteServerVersion(version.Clip(versionText))
	}
}

// peerClaim copies a published version and compatibility number onto a view.
// An omitted compatibility number and an empty version mean the server did
// not publish claims. The client then leaves the peer unmarked and still
// tries the handshake, so an older server does not hide every Connect button.
func peerClaim(versionText string, compat *int) (string, int, bool) {
	clipped := ""
	if versionText != "" {
		clipped = version.Clip(versionText)
	}
	if compat == nil && clipped == "" {
		return "", 0, false
	}
	n := 0
	if compat != nil {
		n = protocol.ClipCompat(*compat)
	}
	if clipped == "" {
		clipped = "unknown"
	}
	return clipped, n, true
}

// incompatible reports whether a direct session cannot be opened with this peer.
// A server that omitted the claim leaves CompatKnown false.
func (p PeerView) incompatible() bool {
	return p.CompatKnown && p.Compat != protocol.Compat
}

// versionDirty reports a published version whose last field is dirty.
// The claim is unsigned. A clean, unknown, or incomplete version is not marked.
func versionDirty(versionText string) bool {
	fields := strings.Fields(versionText)
	return len(fields) == 3 && fields[2] == "dirty"
}

// peerClaimKey identifies the compatibility claim a remembered handshake stop
// belongs to. A later version string alone is not a new claim: the unsigned
// version can change on every presence without the direct protocol changing.
func peerClaimKey(p PeerView) string {
	known := "0"
	if p.CompatKnown {
		known = "1"
	}
	return strconv.Itoa(p.Compat) + "\x00" + known
}

// peerIncompatibleLocked reports whether a direct session must not be opened
// or retried. The peer is blocked when the published compatibility number
// differs, or when a previous handshake already showed another protocol.
// The caller holds c.mu.
func (c *Client) peerIncompatibleLocked(peerID, communityID string) bool {
	if peerID == "" || communityID == "" {
		return false
	}
	for _, peer := range c.peers[communityID] {
		if peer.PeerID == peerID {
			return peer.incompatible() || c.directStop[communityID+"|"+peerID] != ""
		}
	}
	return false
}

// noteDirectStopLocked remembers that this peer cannot finish the current
// handshake. Automatic dials stay stopped until the announced compatibility
// number changes or the peer leaves. The caller holds c.mu.
func (c *Client) noteDirectStopLocked(peerID, communityID string) {
	if peerID == "" || communityID == "" {
		return
	}
	if c.directStop == nil {
		c.directStop = make(map[string]string)
	}
	for _, peer := range c.peers[communityID] {
		if peer.PeerID == peerID {
			c.directStop[communityID+"|"+peerID] = peerClaimKey(peer)
			return
		}
	}
}

// reconcileDirectStopLocked drops a handshake stop when the peer left or
// announced a different compatibility number. The caller holds c.mu.
func (c *Client) reconcileDirectStopLocked(communityID string, views []PeerView) {
	if communityID == "" || len(c.directStop) == 0 {
		return
	}
	current := make(map[string]string, len(views))
	for _, peer := range views {
		current[peer.PeerID] = peerClaimKey(peer)
	}
	prefix := communityID + "|"
	for key, claim := range c.directStop {
		if len(key) <= len(prefix) || key[:len(prefix)] != prefix {
			continue
		}
		peerID := key[len(prefix):]
		if current[peerID] == "" || current[peerID] != claim {
			delete(c.directStop, key)
		}
	}
}
