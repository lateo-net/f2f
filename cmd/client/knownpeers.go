package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"

	"f2f/internal/protocol"
)

const (
	maxKnownPeersFile       = 1 << 20
	maxKnownPeersEntries    = 4096
	maxKnownPeerEndpointLen = 2048
	knownPeersHeader        = "F2FKP1"
	knownPeersAAD           = "f2f known peers v1"
)

// KnownPeer is one endpoint hint. It is never itself an admission record.
type KnownPeer struct {
	PeerID         string `json:"peer_id"`
	Endpoint       string `json:"endpoint"`
	PublicEndpoint string `json:"public_endpoint,omitempty"`
}

// knownPeersDisk is the plaintext shape sealed inside known-peers.enc.
type knownPeersDisk struct {
	Communities map[string][]KnownPeer `json:"communities"`
}

// knownPeersKey derives a key separate from identity signing and chat outbox encryption.
func knownPeersKey(privateKey []byte) [32]byte {
	h := sha256.New()
	h.Write([]byte("f2f known peers encryption v1\x00"))
	h.Write(privateKey)
	var key [32]byte
	copy(key[:], h.Sum(nil))
	return key
}

// sealKnownPeers encrypts and authenticates one plaintext known-peer document.
func sealKnownPeers(plain []byte, privateKey []byte) ([]byte, error) {
	if len(privateKey) == 0 {
		return nil, fmt.Errorf("identity key unavailable for known peers encryption")
	}
	key := knownPeersKey(privateKey)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	sealed := aead.Seal(nil, nonce, plain, []byte(knownPeersAAD))
	blob := append([]byte(knownPeersHeader), nonce...)
	return append(blob, sealed...), nil
}

// openKnownPeers authenticates and decrypts one known-peer document.
func openKnownPeers(blob, privateKey []byte) ([]byte, error) {
	if len(privateKey) == 0 || len(blob) < len(knownPeersHeader) || string(blob[:len(knownPeersHeader)]) != knownPeersHeader {
		return nil, fmt.Errorf("known peers header is invalid")
	}
	key := knownPeersKey(privateKey)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	start := len(knownPeersHeader)
	if len(blob) < start+aead.NonceSize()+aead.Overhead() {
		return nil, fmt.Errorf("known peers file is truncated")
	}
	nonce := blob[start : start+aead.NonceSize()]
	return aead.Open(nil, nonce, blob[start+aead.NonceSize():], []byte(knownPeersAAD))
}

// writeKnownPeersAtomic replaces the encrypted file without exposing a partial write.
func writeKnownPeersAtomic(path string, blob []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".known-peers-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(blob); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// validKnownPeer reports whether a persisted row has canonical IDs and usable endpoints.
func validKnownPeer(peer KnownPeer) bool {
	if !protocol.ValidPeerIDHash(peer.PeerID) || len(peer.Endpoint) > maxKnownPeerEndpointLen || len(peer.PublicEndpoint) > maxKnownPeerEndpointLen {
		return false
	}
	if peer.Endpoint == "" && peer.PublicEndpoint == "" {
		return false
	}
	return protocol.ValidPresenceEndpoint(peer.Endpoint) && protocol.ValidPresenceEndpoint(peer.PublicEndpoint)
}

// knownEndpointsLocked returns cached endpoints for a peer already confirmed by the server.
// The caller holds c.mu and must not treat the result as an admission list.
func (c *Client) knownEndpointsLocked(communityID, peerID string) []string {
	peer, ok := c.knownPeers[communityID][peerID]
	if !ok {
		return nil
	}
	return dialEndpointsForPeer(PeerView{Endpoint: peer.Endpoint, PublicEndpoint: peer.PublicEndpoint})
}

// replaceKnownPeersLocked replaces one community's hints from a fresh server list.
// The caller holds c.mu. It reports whether the persisted snapshot changed.
func (c *Client) replaceKnownPeersLocked(communityID string, views []PeerView) bool {
	if c.knownPeers == nil {
		c.knownPeers = make(map[string]map[string]KnownPeer)
	}
	old := c.knownPeers[communityID]
	next := make(map[string]KnownPeer, len(views))
	for _, view := range views {
		peer := KnownPeer{PeerID: view.PeerID, Endpoint: view.Endpoint, PublicEndpoint: view.PublicEndpoint}
		if validKnownPeer(peer) {
			next[peer.PeerID] = peer
		}
	}
	if len(next) == 0 {
		delete(c.knownPeers, communityID)
	} else {
		c.knownPeers[communityID] = next
	}
	return !maps.Equal(old, next)
}

// noteKnownPeerLocked applies one fresh online event to the endpoint hints.
// The caller holds c.mu. Offline events use removeKnownPeerLocked instead.
func (c *Client) noteKnownPeerLocked(communityID string, view PeerView) bool {
	peer := KnownPeer{PeerID: view.PeerID, Endpoint: view.Endpoint, PublicEndpoint: view.PublicEndpoint}
	if !validKnownPeer(peer) {
		return c.removeKnownPeerLocked(communityID, view.PeerID)
	}
	if c.knownPeers == nil {
		c.knownPeers = make(map[string]map[string]KnownPeer)
	}
	old := c.knownPeers[communityID][view.PeerID]
	if old == peer {
		return false
	}
	if c.knownPeers[communityID] == nil {
		c.knownPeers[communityID] = make(map[string]KnownPeer)
	}
	c.knownPeers[communityID][view.PeerID] = peer
	return true
}

// removeKnownPeerLocked removes one hint after an offline event or community leave.
// The caller holds c.mu.
func (c *Client) removeKnownPeerLocked(communityID, peerID string) bool {
	peers := c.knownPeers[communityID]
	if _, ok := peers[peerID]; !ok {
		return false
	}
	delete(peers, peerID)
	if len(peers) == 0 {
		delete(c.knownPeers, communityID)
	}
	return true
}

// pruneKnownPeersLocked drops hints for communities no longer joined.
// The caller holds c.mu.
func (c *Client) pruneKnownPeersLocked() bool {
	changed := false
	for communityID := range c.knownPeers {
		if _, joined := c.communityByID(communityID); !joined {
			delete(c.knownPeers, communityID)
			changed = true
		}
	}
	return changed
}

// saveKnownPeers writes a deterministic, encrypted snapshot of the local hints.
// The snapshot is capped by peer count; excess entries are hints only and are
// omitted without changing the fresh server admission list.
func (c *Client) saveKnownPeers() error {
	c.knownPeersSaveMu.Lock()
	defer c.knownPeersSaveMu.Unlock()

	type row struct {
		communityID string
		peer        KnownPeer
	}
	c.mu.RLock()
	identityKey := identityPrivateKey(c.identity)
	rows := make([]row, 0)
	invalidPeer := ""
	for communityID, peers := range c.knownPeers {
		for peerID, peer := range peers {
			if peerID != peer.PeerID || !validKnownPeer(peer) {
				invalidPeer = peerID
				break
			}
			rows = append(rows, row{communityID: communityID, peer: peer})
		}
		if invalidPeer != "" {
			break
		}
	}
	c.mu.RUnlock()
	if invalidPeer != "" {
		return fmt.Errorf("invalid known peer %s", invalidPeer)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].communityID != rows[j].communityID {
			return rows[i].communityID < rows[j].communityID
		}
		return rows[i].peer.PeerID < rows[j].peer.PeerID
	})
	if len(rows) > maxKnownPeersEntries {
		rows = rows[:maxKnownPeersEntries]
	}

	path := statePath("known-peers.enc")
	if len(rows) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	// Measure the sealed form, including its header, nonce and GCM tag. The
	// binary search keeps the largest deterministic prefix that fits the file
	// bound; adding a row cannot make the encoded document smaller.
	sealRows := func(rows []row) ([]byte, error) {
		disk := knownPeersDisk{Communities: make(map[string][]KnownPeer)}
		for _, row := range rows {
			disk.Communities[row.communityID] = append(disk.Communities[row.communityID], row.peer)
		}
		plain, err := json.Marshal(disk)
		if err != nil {
			return nil, err
		}
		return sealKnownPeers(plain, identityKey)
	}
	blob, err := sealRows(rows)
	if err != nil {
		return err
	}
	if len(blob) > maxKnownPeersFile {
		lo, hi := 0, len(rows)
		for lo < hi {
			mid := lo + (hi-lo+1)/2
			candidate, err := sealRows(rows[:mid])
			if err != nil {
				return err
			}
			if len(candidate) <= maxKnownPeersFile {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		rows = rows[:lo]
		if len(rows) == 0 {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
			return nil
		}
		blob, err = sealRows(rows)
		if err != nil {
			return err
		}
	}
	return writeKnownPeersAtomic(path, blob)
}

// identityPrivateKey returns a snapshot of the identity private key, if available.
func identityPrivateKey(identity *protocol.PeerIdentity) []byte {
	if identity == nil {
		return nil
	}
	return append([]byte(nil), identity.PrivateKey...)
}

// loadKnownPeers restores encrypted hints without populating the admission list.
func (c *Client) loadKnownPeers() error {
	path := statePath("known-peers.enc")
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Size() > maxKnownPeersFile {
		return fmt.Errorf("known peers file is too large")
	}
	blob, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	c.mu.RLock()
	privateKey := identityPrivateKey(c.identity)
	c.mu.RUnlock()
	plain, err := openKnownPeers(blob, privateKey)
	if err != nil {
		return err
	}
	var disk knownPeersDisk
	if err := json.Unmarshal(plain, &disk); err != nil {
		return err
	}

	// Validate the complete plaintext before publishing any of it. Empty
	// communities are omitted and rewritten on the next save.
	decoded := make(map[string]map[string]KnownPeer, len(disk.Communities))
	entries := 0
	for communityID, rows := range disk.Communities {
		if !protocol.ValidCommunityID(communityID) {
			return fmt.Errorf("invalid known peers community id")
		}
		peers := make(map[string]KnownPeer, len(rows))
		for _, peer := range rows {
			if !validKnownPeer(peer) {
				return fmt.Errorf("invalid known peer %s", peer.PeerID)
			}
			if _, duplicate := peers[peer.PeerID]; duplicate {
				return fmt.Errorf("duplicate known peer %s", peer.PeerID)
			}
			peers[peer.PeerID] = peer
			entries++
		}
		if entries > maxKnownPeersEntries {
			return fmt.Errorf("too many known peers")
		}
		if len(peers) > 0 {
			decoded[communityID] = peers
		}
	}

	c.mu.Lock()
	kept := make(map[string]map[string]KnownPeer, len(decoded))
	changed := len(decoded) != len(disk.Communities)
	for communityID, peers := range decoded {
		if _, joined := c.communityByID(communityID); !joined {
			changed = true
			continue
		}
		kept[communityID] = peers
	}
	c.knownPeers = kept
	c.mu.Unlock()
	if changed {
		return c.saveKnownPeers()
	}
	return nil
}
