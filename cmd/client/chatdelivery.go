package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"f2f/internal/client"
)

const (
	chatDeliveryTTL       = time.Hour
	chatDeliveryRetry     = 15 * time.Second
	maxChatOutboxMessages = 1024
	maxChatOutboxBytes    = 8 << 20
	maxChatOutboxFile     = 16 << 20
	maxSeenDeliveries     = 16384
	maxChatDeliveryBatch  = 10
)

// ChatDelivery is a bounded, one-hour retransmission record for one recipient.
type ChatDelivery struct {
	ID          string `json:"id"`
	CommunityID string `json:"community_id"`
	PeerID      string `json:"peer_id"`
	Payload     string `json:"payload"`
	Created     int64  `json:"created"`
	LastAttempt int64  `json:"last_attempt,omitempty"`
}

// newDeliveryID returns a random identifier used for retransmission deduplication.
func newDeliveryID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// deliveryFrame wraps a chat payload with its deduplication identifier.
func deliveryFrame(id, payload string) []byte {
	return []byte("DELIVERY " + id + "\n" + payload)
}

// deliveryStatus returns the UI state used for a message that has a delivery ID.
func deliveryStatus(id string) string {
	if id == "" {
		return ""
	}
	return "pending"
}

// queueChatDeliveries atomically adds a message to the bounded outbox for its recipients.
func (c *Client) queueChatDeliveries(communityID, payload string, peers []string) (string, error) {
	if len(peers) == 0 {
		return "", nil
	}
	id, err := newDeliveryID()
	if err != nil {
		return "", err
	}
	now := time.Now().Unix()
	c.mu.Lock()
	c.pruneChatOutboxLocked(time.Now())
	unique := make(map[string]bool, len(peers))
	additions := make([]ChatDelivery, 0, len(peers))
	for _, peer := range peers {
		if peer == "" || peer == c.identity.ID || unique[peer] {
			continue
		}
		unique[peer] = true
		additions = append(additions, ChatDelivery{ID: id, CommunityID: communityID, PeerID: peer, Payload: payload, Created: now})
	}
	if len(c.chatOutbox)+len(additions) > maxChatOutboxMessages || chatOutboxBytes(c.chatOutbox)+chatOutboxBytes(additions) > maxChatOutboxBytes {
		c.mu.Unlock()
		return "", fmt.Errorf("message outbox full; retry after pending messages expire or are delivered")
	}
	c.chatOutbox = append(c.chatOutbox, additions...)
	c.mu.Unlock()
	if err := c.persistChatOutbox(); err != nil {
		log.Printf("save pending chat messages: %v", err)
	}
	return id, nil
}

// chatOutboxBytes estimates the memory and disk footprint of queued records.
func chatOutboxBytes(items []ChatDelivery) int {
	n := 0
	for _, item := range items {
		n += len(item.ID) + len(item.CommunityID) + len(item.PeerID) + len(item.Payload) + 64
	}
	return n
}

// pruneChatOutboxLocked removes expired retries and deduplication entries.
// The caller must hold c.mu for writing.
func (c *Client) pruneChatOutboxLocked(now time.Time) bool {
	oldLen := len(c.chatOutbox)
	cutoff := now.Add(-chatDeliveryTTL).Unix()
	kept := c.chatOutbox[:0]
	expired := make(map[string]bool)
	for _, item := range c.chatOutbox {
		if item.Created >= cutoff {
			kept = append(kept, item)
		} else {
			expired[item.ID] = true
		}
	}
	c.chatOutbox = kept
	for id := range expired {
		stillPending := false
		for _, item := range c.chatOutbox {
			if item.ID == id {
				stillPending = true
				break
			}
		}
		if !stillPending {
			c.setDeliveryStatusLocked(id, "expired")
		}
	}
	for key, seen := range c.seenDeliveries {
		if now.Sub(seen) > chatDeliveryTTL {
			delete(c.seenDeliveries, key)
		}
	}
	return oldLen != len(kept)
}

// setDeliveryStatusLocked updates a local chat echo while the client mutex is held.
func (c *Client) setDeliveryStatusLocked(id, status string) {
	for communityID, messages := range c.chat {
		for i := range messages {
			if messages[i].DeliveryID == id {
				messages[i].DeliveryStatus = status
			}
		}
		c.chat[communityID] = messages
	}
	for peerID, messages := range c.pm {
		for i := range messages {
			if messages[i].DeliveryID == id {
				messages[i].DeliveryStatus = status
			}
		}
		c.pm[peerID] = messages
	}
}

// retryChatDeliveries retries due records through direct links or the encrypted relay.
func (c *Client) retryChatDeliveries() {
	now := time.Now().Unix()
	c.mu.RLock()
	peers := make(map[string]bool)
	for _, item := range c.chatOutbox {
		if item.LastAttempt == 0 || now-item.LastAttempt >= int64(chatDeliveryRetry.Seconds()) {
			peers[item.PeerID] = true
		}
	}
	c.mu.RUnlock()
	for peer := range peers {
		c.sendPendingChatToPeer(peer)
	}
	if c.expireChatDeliveries() {
		if err := c.persistChatOutbox(); err != nil {
			log.Printf("save pending chat messages: %v", err)
		}
	}
}

// chatUsesDirectLink reports whether a chat frame for communityID may travel
// on the current direct link to peerID. A link opened for another community
// would make the receiver store the frame under that other community.
// The caller holds c.mu.
func (c *Client) chatUsesDirectLink(peerID, communityID string) bool {
	_, linked := c.conns[peerID]
	return linked && communityID != "" && c.linkCommunity[peerID] == communityID
}

// sendPendingChatToPeer sends due queue entries to one peer without holding c.mu during network I/O.
func (c *Client) sendPendingChatToPeer(peerID string) {
	now := time.Now().Unix()
	c.mu.Lock()
	changed := c.pruneChatOutboxLocked(time.Now())
	sec := c.conns[peerID]
	relay := c.relayMode[peerID]
	server := c.config.ServerURL
	secrets := make(map[string]string, len(c.config.Communities))
	for _, community := range c.config.Communities {
		secrets[community.ID] = community.Secret
	}
	var due []ChatDelivery
	var direct []bool
	for i := range c.chatOutbox {
		item := &c.chatOutbox[i]
		if item.PeerID != peerID || (item.LastAttempt != 0 && now-item.LastAttempt < int64(chatDeliveryRetry.Seconds())) {
			continue
		}
		present := relay
		if !present {
			for _, peer := range c.peers[item.CommunityID] {
				if peer.PeerID == peerID {
					present = true
					break
				}
			}
		}
		if sec == nil && !present {
			continue
		}
		item.LastAttempt = now
		due = append(due, *item)
		direct = append(direct, c.chatUsesDirectLink(peerID, item.CommunityID))
		changed = true
		if len(due) >= maxChatDeliveryBatch {
			break
		}
	}
	c.mu.Unlock()
	if changed {
		if err := c.persistChatOutbox(); err != nil {
			log.Printf("save pending chat messages: %v", err)
		}
	}
	for i, item := range due {
		frame := deliveryFrame(item.ID, item.Payload)
		// A frame carries no community id. The receiver stores it under the
		// community of the session, so a link opened for another community
		// must not carry this message. The encrypted relay keeps that scope.
		if sec != nil && direct[i] {
			if err := sec.WriteMessage(frame); err == nil {
				continue
			} else {
				log.Printf("send pending chat to %s: %v", peerID[:min(8, len(peerID))], err)
			}
		}
		secret := secrets[item.CommunityID]
		if secret == "" {
			continue
		}
		if err := client.RelayMessage(server, item.CommunityID, secret, peerID, string(frame), c.identity); err != nil {
			log.Printf("relay pending chat to %s: %v", peerID[:min(8, len(peerID))], err)
		}
	}
}

// expireChatDeliveries prunes expired records and reports whether the outbox changed.
func (c *Client) expireChatDeliveries() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pruneChatOutboxLocked(time.Now())
}

// acceptChatDelivery deduplicates a retransmitted message, stores it, then acknowledges it.
func (c *Client) acceptChatDelivery(from, communityID, id string, payload []byte) {
	key := communityID + "|" + from + "|" + id
	c.mu.Lock()
	if c.seenDeliveries == nil {
		c.seenDeliveries = make(map[string]time.Time)
	}
	c.pruneChatOutboxLocked(time.Now())
	_, duplicate := c.seenDeliveries[key]
	if !duplicate {
		if len(c.seenDeliveries) >= maxSeenDeliveries {
			var oldestKey string
			var oldest time.Time
			for seenKey, seenAt := range c.seenDeliveries {
				if oldest.IsZero() || seenAt.Before(oldest) {
					oldestKey, oldest = seenKey, seenAt
				}
			}
			delete(c.seenDeliveries, oldestKey)
		}
		c.seenDeliveries[key] = time.Now()
	}
	c.mu.Unlock()
	if !duplicate {
		c.handleMessage(from, communityID, payload)
	}
	c.sendChatDeliveryAck(from, communityID, id)
}

// sendChatDeliveryAck returns a delivery receipt directly or through the encrypted relay.
func (c *Client) sendChatDeliveryAck(peerID, communityID, id string) {
	c.mu.RLock()
	sec := c.conns[peerID]
	direct := c.chatUsesDirectLink(peerID, communityID)
	server := c.config.ServerURL
	secret := ""
	for _, community := range c.config.Communities {
		if community.ID == communityID {
			secret = community.Secret
			break
		}
	}
	c.mu.RUnlock()
	ack := []byte("DELIVERY_ACK " + id)
	// The receipt follows the same community as the message. A link opened
	// for another community would otherwise acknowledge it on that session.
	if sec != nil && direct && sec.WriteMessage(ack) == nil {
		return
	}
	if secret == "" {
		return
	}
	if err := client.RelayMessage(server, communityID, secret, peerID, string(ack), c.identity); err != nil {
		log.Printf("send chat receipt to %s: %v", peerID[:min(8, len(peerID))], err)
	}
}

// acknowledgeChatDelivery removes the matching sender-side queue entry.
func (c *Client) acknowledgeChatDelivery(peerID, id string) {
	c.mu.Lock()
	kept := c.chatOutbox[:0]
	for _, item := range c.chatOutbox {
		if item.PeerID != peerID || item.ID != id {
			kept = append(kept, item)
		}
	}
	changed := len(kept) != len(c.chatOutbox)
	c.chatOutbox = kept
	if changed {
		stillPending := false
		for _, item := range c.chatOutbox {
			if item.ID == id {
				stillPending = true
				break
			}
		}
		if !stillPending {
			c.setDeliveryStatusLocked(id, "delivered")
		}
	}
	c.mu.Unlock()
	if changed {
		if err := c.persistChatOutbox(); err != nil {
			log.Printf("save pending chat messages: %v", err)
		}
	}
}

// persistChatOutbox writes pending deliveries as authenticated ciphertext when the option is enabled.
func (c *Client) persistChatOutbox() error {
	c.outboxSaveMu.Lock()
	defer c.outboxSaveMu.Unlock()
	c.mu.RLock()
	enabled := c.config.PersistChatOutbox
	items := append([]ChatDelivery(nil), c.chatOutbox...)
	identity := c.identity
	c.mu.RUnlock()
	path := statePath("chat-outbox.enc")
	if !enabled || len(items) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if identity == nil || len(identity.PrivateKey) == 0 {
		return fmt.Errorf("identity key unavailable for chat outbox encryption")
	}
	plain, err := json.Marshal(items)
	if err != nil {
		return err
	}
	key := chatOutboxKey(identity.PrivateKey)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	sealed := aead.Seal(nil, nonce, plain, []byte("f2f chat outbox v1"))
	blob := append([]byte("F2FCO1"), nonce...)
	blob = append(blob, sealed...)
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".chat-outbox-*.tmp")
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

// chatOutboxKey derives an AES key from the local identity key, separating outbox encryption from protocol signing.
func chatOutboxKey(privateKey []byte) [32]byte {
	h := sha256.New()
	h.Write([]byte("f2f chat outbox encryption v1\x00"))
	h.Write(privateKey)
	var key [32]byte
	copy(key[:], h.Sum(nil))
	return key
}

// loadChatOutbox decrypts and restores only unexpired pending deliveries.
func (c *Client) loadChatOutbox() error {
	c.mu.RLock()
	enabled := c.config.PersistChatOutbox
	identity := c.identity
	c.mu.RUnlock()
	if !enabled {
		return nil
	}
	path := statePath("chat-outbox.enc")
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Size() > maxChatOutboxFile {
		return fmt.Errorf("encrypted chat outbox is too large")
	}
	blob, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if identity == nil || len(identity.PrivateKey) == 0 || len(blob) < len("F2FCO1") {
		return fmt.Errorf("encrypted chat outbox header is invalid")
	}
	if string(blob[:6]) != "F2FCO1" {
		return fmt.Errorf("encrypted chat outbox version is unknown")
	}
	key := chatOutboxKey(identity.PrivateKey)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	start := len("F2FCO1")
	if len(blob) < start+aead.NonceSize()+aead.Overhead() {
		return fmt.Errorf("encrypted chat outbox is truncated")
	}
	nonce := blob[start : start+aead.NonceSize()]
	plain, err := aead.Open(nil, nonce, blob[start+aead.NonceSize():], []byte("f2f chat outbox v1"))
	if err != nil {
		return fmt.Errorf("decrypt chat outbox: %w", err)
	}
	var items []ChatDelivery
	if err := json.Unmarshal(plain, &items); err != nil {
		return err
	}
	if len(items) > maxChatOutboxMessages || chatOutboxBytes(items) > maxChatOutboxBytes {
		return fmt.Errorf("decrypted chat outbox exceeds configured limits")
	}
	c.mu.Lock()
	c.chatOutbox = items
	pruned := c.pruneChatOutboxLocked(time.Now())
	for i := range c.chatOutbox {
		c.chatOutbox[i].LastAttempt = 0
	}
	c.restorePendingLocalMessagesLocked(c.chatOutbox)
	c.mu.Unlock()
	if pruned {
		return c.persistChatOutbox()
	}
	return nil
}

// restorePendingLocalMessagesLocked rebuilds local echoes for queued messages after a restart.
func (c *Client) restorePendingLocalMessagesLocked(items []ChatDelivery) {
	seen := make(map[string]bool)
	for _, item := range items {
		if seen[item.ID] {
			continue
		}
		seen[item.ID] = true
		switch {
		case strings.HasPrefix(item.Payload, "CHAT "):
			msgs := c.chat[item.CommunityID]
			msgs = append(msgs, ChatMsg{From: c.identity.ID, Text: strings.TrimPrefix(item.Payload, "CHAT "), TS: item.Created, DeliveryID: item.ID, DeliveryStatus: "pending"})
			if len(msgs) > 200 {
				msgs = msgs[len(msgs)-200:]
			}
			c.chat[item.CommunityID] = msgs
		case strings.HasPrefix(item.Payload, "PM "):
			msgs := c.pm[item.PeerID]
			msgs = append(msgs, ChatMsg{From: c.identity.ID, Peer: item.PeerID, Text: strings.TrimPrefix(item.Payload, "PM "), TS: item.Created, PM: true, DeliveryID: item.ID, DeliveryStatus: "pending"})
			if len(msgs) > 200 {
				msgs = msgs[len(msgs)-200:]
			}
			c.pm[item.PeerID] = msgs
		}
	}
}

// deliveryPayload splits an authenticated retransmission frame into its ID and original chat wire message.
func deliveryPayload(raw []byte) (string, []byte, bool) {
	const prefix = "DELIVERY "
	if !strings.HasPrefix(string(raw), prefix) {
		return "", nil, false
	}
	i := strings.IndexByte(string(raw[len(prefix):]), '\n')
	if i < 0 {
		return "", nil, false
	}
	i += len(prefix)
	id := string(raw[len(prefix):i])
	if len(id) != 32 {
		return "", nil, false
	}
	if _, err := hex.DecodeString(id); err != nil {
		return "", nil, false
	}
	return id, raw[i+1:], true
}

// isDeliveryAck reports and extracts a well-formed acknowledgement frame.
func isDeliveryAck(raw []byte) (string, bool) {
	const prefix = "DELIVERY_ACK "
	text := string(raw)
	if !strings.HasPrefix(text, prefix) {
		return "", false
	}
	id := strings.TrimSpace(strings.TrimPrefix(text, prefix))
	if len(id) != 32 {
		return "", false
	}
	if _, err := hex.DecodeString(id); err != nil {
		return "", false
	}
	return id, true
}
