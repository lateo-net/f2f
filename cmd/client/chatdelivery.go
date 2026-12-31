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
	"f2f/internal/session"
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

// queueChatDeliveriesLocked adds a message to the bounded outbox for its
// recipients. The caller holds c.mu; checking the expected configuration here
// makes the queue mutation atomic with leave, rejoin, and server changes.
func (c *Client) queueChatDeliveriesLocked(comm CommunityConfig, server string, generation uint64, payload string, peers []string) (string, error) {
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		return "", fmt.Errorf("community configuration changed")
	}
	if len(peers) == 0 {
		return "", nil
	}
	id, err := newDeliveryID()
	if err != nil {
		return "", err
	}
	now := time.Now().Unix()
	c.pruneChatOutboxLocked(time.Now())
	unique := make(map[string]bool, len(peers))
	additions := make([]ChatDelivery, 0, len(peers))
	for _, peer := range peers {
		if peer == "" || peer == c.identity.ID || unique[peer] {
			continue
		}
		unique[peer] = true
		additions = append(additions, ChatDelivery{ID: id, CommunityID: comm.ID, PeerID: peer, Payload: payload, Created: now})
	}
	if len(c.chatOutbox)+len(additions) > maxChatOutboxMessages || chatOutboxBytes(c.chatOutbox)+chatOutboxBytes(additions) > maxChatOutboxBytes {
		return "", fmt.Errorf("message outbox full; retry after pending messages expire or are delivered")
	}
	c.chatOutbox = append(c.chatOutbox, additions...)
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
	// The pair (community, ID) is the status key: IDs are unique per message,
	// but a peer can receive similar IDs in different communities.
	expired := make(map[[2]string]bool)
	for _, item := range c.chatOutbox {
		if item.Created >= cutoff {
			kept = append(kept, item)
		} else {
			expired[[2]string{item.CommunityID, item.ID}] = true
		}
	}
	c.chatOutbox = kept
	for key := range expired {
		stillPending := false
		for _, item := range c.chatOutbox {
			if item.CommunityID == key[0] && item.ID == key[1] {
				stillPending = true
				break
			}
		}
		if !stillPending {
			c.setDeliveryStatusLocked(key[0], key[1], "expired")
		}
	}
	for key, seen := range c.seenDeliveries {
		if now.Sub(seen) > chatDeliveryTTL {
			delete(c.seenDeliveries, key)
		}
	}
	return oldLen != len(kept)
}

// setDeliveryStatusLocked updates only the local echo owned by communityID.
// The caller holds c.mu for writing.
func (c *Client) setDeliveryStatusLocked(communityID, id, status string) {
	for cid, messages := range c.chat {
		if cid != communityID {
			continue
		}
		for i := range messages {
			if messages[i].DeliveryID == id && messages[i].CommunityID == communityID {
				messages[i].DeliveryStatus = status
			}
		}
		c.chat[cid] = messages
	}
	for peerID, messages := range c.pm {
		for i := range messages {
			if messages[i].DeliveryID == id && messages[i].CommunityID == communityID {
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
	sec := c.conns[peerID]
	return sec != nil && communityID != "" && c.linkCommunity[peerID] == communityID &&
		!c.relayModeFor(peerID, communityID) && c.peerAdmittedLocked(peerID, communityID)
}

// chatDeliveryCurrentLocked reports whether an attempted delivery still belongs
// to the configuration snapshot that selected it and is still queued. The caller
// holds c.mu for reading or writing.
func (c *Client) chatDeliveryCurrentLocked(item ChatDelivery, generation uint64, server string) bool {
	if generation != c.configGeneration || server != c.config.ServerURL || !c.peerAdmittedLocked(item.PeerID, item.CommunityID) {
		return false
	}
	for _, queued := range c.chatOutbox {
		if queued.ID == item.ID && queued.CommunityID == item.CommunityID && queued.PeerID == item.PeerID &&
			queued.Payload == item.Payload && queued.Created == item.Created && queued.LastAttempt == item.LastAttempt {
			return true
		}
	}
	return false
}

// sendPendingChatToPeer sends due queue entries to one peer without holding c.mu during network I/O.
func (c *Client) sendPendingChatToPeer(peerID string) {
	defer recoverP2P("chat delivery")
	now := time.Now().Unix()
	c.mu.Lock()
	changed := c.pruneChatOutboxLocked(time.Now())
	sec := c.conns[peerID]
	server := c.config.ServerURL
	generation := c.configGeneration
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
		// A global relay flag must never substitute for current membership in
		// the message's own community. The peer may be online in another one.
		// Once membership is established, retain the original fallback: a
		// missing direct connection may still use the encrypted relay.
		present := false
		for _, peer := range c.peers[item.CommunityID] {
			if peer.PeerID == peerID {
				present = true
				break
			}
		}
		if !present {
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
		c.mu.RLock()
		current := c.chatDeliveryCurrentLocked(item, generation, server)
		if direct[i] {
			current = current && c.conns[peerID] == sec && c.chatUsesDirectLink(peerID, item.CommunityID)
		}
		c.mu.RUnlock()
		if !current {
			continue
		}
		frame := deliveryFrame(item.ID, item.Payload)
		// A frame carries no community id. The receiver stores it under the
		// community of the session, so a link opened for another community
		// must not carry this message. The encrypted relay keeps that scope.
		if sec != nil && direct[i] {
			if err := c.writeDirectMessage(peerID, item.CommunityID, sec, frame); err == nil {
				continue
			} else {
				log.Printf("send pending chat to %s: %v", peerID[:min(8, len(peerID))], err)
			}
		}
		// A direct write can take time. Recheck the snapshot before falling back
		// to the relay so leave/rejoin cannot turn it into a new delivery.
		c.mu.RLock()
		current = c.chatDeliveryCurrentLocked(item, generation, server)
		c.mu.RUnlock()
		if !current {
			continue
		}
		secret := secrets[item.CommunityID]
		if secret == "" || !c.serverWorkAllowed() {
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

// acceptChatDelivery deduplicates a retransmitted chat message, stores it, then
// acknowledges it. Only CHAT/PM payloads are accepted: recursively dispatching an
// arbitrary inner frame would let a peer inject delivery acknowledgements or other
// protocol messages. Admission, storage, and deduplication share one critical section.
func (c *Client) acceptChatDelivery(from, communityID, id string, payload []byte) {
	c.acceptChatDeliveryForSession(from, communityID, id, payload, nil)
}

// acceptChatDeliveryForSession deduplicates and stores a delivery only while
// the direct session that carried it is still current.
func (c *Client) acceptChatDeliveryForSession(from, communityID, id string, payload []byte, sec *session.SecureConn) {
	wire := string(payload)
	if !strings.HasPrefix(wire, "CHAT ") && !strings.HasPrefix(wire, "PM ") {
		return
	}
	text, pm, ok := c.prepareChatMessage(communityID, payload)
	if !ok {
		return
	}
	key := communityID + "|" + from + "|" + id
	c.mu.Lock()
	if !c.peerAdmittedLocked(from, communityID) || !c.directFrameAllowedLocked(from, communityID, sec) {
		c.mu.Unlock()
		return
	}
	if c.seenDeliveries == nil {
		c.seenDeliveries = make(map[string]time.Time)
	}
	c.pruneChatOutboxLocked(time.Now())
	_, duplicate := c.seenDeliveries[key]
	if duplicate {
		c.mu.Unlock()
		c.sendChatDeliveryAckForSession(from, communityID, id, sec)
		return
	}
	if len(c.seenDeliveries) >= maxSeenDeliveries {
		// Never evict a live entry to make room: doing so would make a replay
		// inside the one-hour deduplication window acceptable again. Refuse the
		// new delivery without acknowledging it; expired entries are pruned above,
		// and a later retry can succeed after the cache has room.
		c.mu.Unlock()
		return
	}
	muted := c.muted[from]
	if !muted {
		c.storeChatLocked(from, communityID, text, pm)
	}
	// A mute suppresses display, not receipt: record and acknowledge the
	// delivery so a muted peer does not cause an endless retransmission loop.
	c.seenDeliveries[key] = time.Now()
	c.mu.Unlock()
	if !muted {
		c.logChatMessage(from, communityID, text, pm, false)
	}
	c.sendChatDeliveryAckForSession(from, communityID, id, sec)
}

// sendChatDeliveryAck returns a delivery receipt directly or through the encrypted relay.
func (c *Client) sendChatDeliveryAck(peerID, communityID, id string) {
	c.sendChatDeliveryAckForSession(peerID, communityID, id, nil)
}

// sendChatDeliveryAckForSession keeps a receipt on the session that carried the
// delivery. If that session was replaced, the receipt is dropped instead of being
// sent through a different direct link or relay.
func (c *Client) sendChatDeliveryAckForSession(peerID, communityID, id string, expected *session.SecureConn) {
	ack := []byte("DELIVERY_ACK " + id)
	if expected != nil {
		_ = c.writeDirectMessage(peerID, communityID, expected, ack)
		return
	}
	c.mu.RLock()
	if !c.peerAdmittedLocked(peerID, communityID) {
		c.mu.RUnlock()
		return
	}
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
	// The receipt follows the same community as the message. A link opened
	// for another community would otherwise acknowledge it on that session.
	if sec != nil && direct && c.writeDirectMessage(peerID, communityID, sec, ack) == nil {
		return
	}
	if secret == "" || !c.peerCurrentlyAdmitted(peerID, communityID) || !c.serverWorkAllowed() {
		return
	}
	if err := client.RelayMessage(server, communityID, secret, peerID, string(ack), c.identity); err != nil {
		log.Printf("send chat receipt to %s: %v", peerID[:min(8, len(peerID))], err)
	}
}

// acknowledgeChatDelivery removes only the sender-side queue entry for this
// peer, community, and delivery ID. A receipt from another community must not
// mark a message in this community as delivered.
func (c *Client) acknowledgeChatDelivery(peerID, communityID, id string) {
	c.acknowledgeChatDeliveryForSession(peerID, communityID, id, nil)
}

// acknowledgeChatDeliveryForSession removes a queued delivery only while the
// session carrying the acknowledgement is still current.
func (c *Client) acknowledgeChatDeliveryForSession(peerID, communityID, id string, sec *session.SecureConn) {
	c.mu.Lock()
	if !c.peerAdmittedLocked(peerID, communityID) || !c.directFrameAllowedLocked(peerID, communityID, sec) {
		c.mu.Unlock()
		return
	}
	kept := c.chatOutbox[:0]
	for _, item := range c.chatOutbox {
		if item.PeerID != peerID || item.CommunityID != communityID || item.ID != id {
			kept = append(kept, item)
		}
	}
	changed := len(kept) != len(c.chatOutbox)
	c.chatOutbox = kept
	if changed {
		stillPending := false
		for _, item := range c.chatOutbox {
			// A broadcast uses one delivery ID for several recipient rows.
			// One acknowledgement is not enough while any recipient still has
			// a pending row in this community.
			if item.CommunityID == communityID && item.ID == id {
				stillPending = true
				break
			}
		}
		if !stillPending {
			c.setDeliveryStatusLocked(communityID, id, "delivered")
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
	// The outbox is local to the identity, not to one community. Restore only
	// rows whose community is still joined; otherwise a removed room can be
	// recreated in the UI (or in a later leave/rejoin) from an old disk file.
	kept := items[:0]
	removed := false
	for _, item := range items {
		_, joined := c.communityByID(item.CommunityID)
		if item.CommunityID == "" || !joined {
			removed = true
			continue
		}
		kept = append(kept, item)
	}
	items = kept
	c.chatOutbox = items
	pruned := c.pruneChatOutboxLocked(time.Now())
	for i := range c.chatOutbox {
		c.chatOutbox[i].LastAttempt = 0
	}
	c.restorePendingLocalMessagesLocked(c.chatOutbox)
	c.mu.Unlock()
	if pruned || removed {
		return c.persistChatOutbox()
	}
	return nil
}

// restorePendingLocalMessagesLocked rebuilds local echoes for queued messages after a restart.
func (c *Client) restorePendingLocalMessagesLocked(items []ChatDelivery) {
	seen := make(map[[2]string]bool)
	for _, item := range items {
		key := [2]string{item.CommunityID, item.ID}
		if seen[key] {
			continue
		}
		seen[key] = true
		switch {
		case strings.HasPrefix(item.Payload, "CHAT "):
			msgs := c.chat[item.CommunityID]
			msgs = append(msgs, ChatMsg{From: c.identity.ID, CommunityID: item.CommunityID, Text: strings.TrimPrefix(item.Payload, "CHAT "), TS: item.Created, DeliveryID: item.ID, DeliveryStatus: "pending"})
			if len(msgs) > 200 {
				msgs = msgs[len(msgs)-200:]
			}
			c.chat[item.CommunityID] = msgs
		case strings.HasPrefix(item.Payload, "PM "):
			msgs := c.pm[item.PeerID]
			msgs = append(msgs, ChatMsg{From: c.identity.ID, CommunityID: item.CommunityID, Peer: item.PeerID, Text: strings.TrimPrefix(item.Payload, "PM "), TS: item.Created, PM: true, DeliveryID: item.ID, DeliveryStatus: "pending"})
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
	// Delivery IDs are generated in lowercase. Canonicalize accepted hex so a
	// case variant cannot bypass the recipient's deduplication key.
	id = strings.ToLower(id)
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
	// Match the canonical lowercase ID used by outgoing deliveries.
	id = strings.ToLower(id)
	return id, true
}
