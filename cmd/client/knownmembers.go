package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"time"

	"f2f/internal/protocol"
)

const (
	// knownMemberTTL is how long one observed peer stays in the local memory.
	// A later sighting refreshes this age. The bound is the planned 24 hours.
	knownMemberTTL = 24 * time.Hour
	// maxKnownMemberEntries bounds the in-memory and persisted member set.
	maxKnownMemberEntries = 4096
	// maxKnownMembersFile bounds the sealed memory file.
	maxKnownMembersFile = 1 << 20
	knownMembersHeader  = "F2FKM1"
	knownMembersAAD     = "f2f known members v1"
	knownMembersFile    = "known-members.enc"
)

// knownMember is one peer this client has actually observed. It is not an
// endpoint hint: known-peers.enc alone never creates this record.
type knownMember struct {
	PeerID string `json:"peer_id"`
	Seen   int64  `json:"seen"`
}

// knownMembersDisk is the plaintext shape sealed inside known-members.enc.
type knownMembersDisk struct {
	Communities map[string][]knownMember `json:"communities"`
}

// knownMembersKey derives a key separate from endpoint-hint encryption.
func knownMembersKey(privateKey []byte) [32]byte {
	h := sha256.New()
	h.Write([]byte("f2f known members encryption v1\x00"))
	h.Write(privateKey)
	var key [32]byte
	copy(key[:], h.Sum(nil))
	return key
}

// sealKnownMembers encrypts and authenticates one known-member document.
func sealKnownMembers(plain []byte, privateKey []byte) ([]byte, error) {
	if len(privateKey) == 0 {
		return nil, fmt.Errorf("identity key unavailable for known members encryption")
	}
	key := knownMembersKey(privateKey)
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
	sealed := aead.Seal(nil, nonce, plain, []byte(knownMembersAAD))
	return append(append([]byte(knownMembersHeader), nonce...), sealed...), nil
}

// openKnownMembers authenticates and decrypts one known-member document.
func openKnownMembers(blob, privateKey []byte) ([]byte, error) {
	if len(privateKey) == 0 || len(blob) < len(knownMembersHeader) || string(blob[:len(knownMembersHeader)]) != knownMembersHeader {
		return nil, fmt.Errorf("known members header is invalid")
	}
	key := knownMembersKey(privateKey)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	start := len(knownMembersHeader)
	if len(blob) < start+aead.NonceSize()+aead.Overhead() {
		return nil, fmt.Errorf("known members file is truncated")
	}
	nonce := blob[start : start+aead.NonceSize()]
	return aead.Open(nil, nonce, blob[start+aead.NonceSize():], []byte(knownMembersAAD))
}

// noteKnownMemberLocked records that peerID was observed in communityID.
// A new sighting refreshes the 24-hour age. The caller holds c.mu.
func (c *Client) noteKnownMemberLocked(communityID, peerID string, now time.Time) bool {
	if !protocol.ValidCommunityID(communityID) || !protocol.ValidPeerIDHash(peerID) {
		return false
	}
	if c.identity != nil && peerID == c.identity.ID {
		return false
	}
	if c.knownMembers == nil {
		c.knownMembers = make(map[string]map[string]time.Time)
	}
	c.expireKnownMembersLocked(now)
	members := c.knownMembers[communityID]
	if members == nil {
		members = make(map[string]time.Time)
		c.knownMembers[communityID] = members
	}
	if _, exists := members[peerID]; !exists && c.knownMemberCountLocked() >= maxKnownMemberEntries {
		return false
	}
	previous := members[peerID]
	members[peerID] = now
	return previous.IsZero() || !previous.Equal(now)
}

// knownMemberLocked reports whether communityID still remembers peerID.
// The caller holds c.mu.
func (c *Client) knownMemberLocked(communityID, peerID string, now time.Time) bool {
	c.expireKnownMembersLocked(now)
	seen, ok := c.knownMembers[communityID][peerID]
	return ok && now.Sub(seen) < knownMemberTTL
}

// knownMemberCountLocked counts remembered peers across communities.
// The caller holds c.mu.
func (c *Client) knownMemberCountLocked() int {
	n := 0
	for _, members := range c.knownMembers {
		n += len(members)
	}
	return n
}

// expireKnownMembersLocked drops memories older than 24 hours.
// The caller holds c.mu.
func (c *Client) expireKnownMembersLocked(now time.Time) {
	for communityID, members := range c.knownMembers {
		for peerID, seen := range members {
			if now.Sub(seen) >= knownMemberTTL {
				delete(members, peerID)
			}
		}
		if len(members) == 0 {
			delete(c.knownMembers, communityID)
		}
	}
}

// saveKnownMembers writes the encrypted 24-hour member memory.
func (c *Client) saveKnownMembers() error {
	c.knownMembersSaveMu.Lock()
	defer c.knownMembersSaveMu.Unlock()

	c.mu.Lock()
	c.expireKnownMembersLocked(time.Now())
	privateKey := identityPrivateKey(c.identity)
	type row struct {
		communityID string
		member      knownMember
	}
	var rows []row
	for communityID, members := range c.knownMembers {
		for peerID, seen := range members {
			rows = append(rows, row{communityID: communityID, member: knownMember{PeerID: peerID, Seen: seen.Unix()}})
		}
	}
	c.mu.Unlock()

	path := statePath(knownMembersFile)
	if len(rows) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].communityID != rows[j].communityID {
			return rows[i].communityID < rows[j].communityID
		}
		return rows[i].member.PeerID < rows[j].member.PeerID
	})
	if len(rows) > maxKnownMemberEntries {
		rows = rows[:maxKnownMemberEntries]
	}
	disk := knownMembersDisk{Communities: make(map[string][]knownMember)}
	for _, item := range rows {
		disk.Communities[item.communityID] = append(disk.Communities[item.communityID], item.member)
	}
	plain, err := json.Marshal(disk)
	if err != nil {
		return err
	}
	blob, err := sealKnownMembers(plain, privateKey)
	if err != nil {
		return err
	}
	if len(blob) > maxKnownMembersFile {
		return fmt.Errorf("known members file is too large")
	}
	return writeKnownPeersAtomic(path, blob)
}

// loadKnownMembers restores the encrypted member memory. Expired rows are dropped.
// The memory does not admit a peer by itself.
func (c *Client) loadKnownMembers() error {
	path := statePath(knownMembersFile)
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Size() > maxKnownMembersFile {
		return fmt.Errorf("known members file is too large")
	}
	blob, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	c.mu.RLock()
	privateKey := identityPrivateKey(c.identity)
	c.mu.RUnlock()
	plain, err := openKnownMembers(blob, privateKey)
	if err != nil {
		return err
	}
	var disk knownMembersDisk
	if err := json.Unmarshal(plain, &disk); err != nil {
		return err
	}
	now := time.Now()
	loaded := make(map[string]map[string]time.Time)
	count := 0
	for communityID, rows := range disk.Communities {
		if !protocol.ValidCommunityID(communityID) {
			return fmt.Errorf("invalid known members community id")
		}
		for _, row := range rows {
			if !protocol.ValidPeerIDHash(row.PeerID) || row.Seen <= 0 {
				return fmt.Errorf("invalid known member")
			}
			seen := time.Unix(row.Seen, 0)
			if now.Sub(seen) >= knownMemberTTL || seen.After(now.Add(time.Minute)) {
				continue
			}
			if count >= maxKnownMemberEntries {
				break
			}
			if loaded[communityID] == nil {
				loaded[communityID] = make(map[string]time.Time)
			}
			loaded[communityID][row.PeerID] = seen
			count++
		}
	}
	c.mu.Lock()
	c.knownMembers = loaded
	c.mu.Unlock()
	return nil
}
