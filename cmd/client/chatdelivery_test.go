package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// newChatDeliveryTestClient builds an isolated client with its own state directory.
func newChatDeliveryTestClient(t *testing.T) *Client {
	t.Helper()
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestDeliveryRejectsNestedControlFrame ensures a delivery cannot inject another protocol frame.
func TestDeliveryRejectsNestedControlFrame(t *testing.T) {
	c := newChatDeliveryTestClient(t)
	const cid = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const peer = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const deliveryID = "dddddddddddddddddddddddddddddddd"
	c.peers[cid] = []PeerView{{PeerID: peer}}
	c.chatOutbox = []ChatDelivery{{
		ID: deliveryID, CommunityID: cid, PeerID: peer, Payload: "CHAT pending", Created: time.Now().Unix(),
	}}

	c.acceptChatDelivery(peer, cid, strings.Repeat("e", 32), []byte("DELIVERY_ACK "+deliveryID))
	if len(c.chatOutbox) != 1 {
		t.Fatal("nested acknowledgement removed a pending delivery")
	}
	if len(c.chat[cid]) != 0 {
		t.Fatal("nested control frame was stored as a chat message")
	}
	if len(c.seenDeliveries) != 0 {
		t.Fatal("rejected delivery was marked as seen")
	}
}

// TestDeliveryAckIsScopedToCommunity ensures receipts cannot cross community boundaries.
func TestDeliveryAckIsScopedToCommunity(t *testing.T) {
	c := newChatDeliveryTestClient(t)
	const communityA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const communityB = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	const peer = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const deliveryID = "dddddddddddddddddddddddddddddddd"
	c.peers[communityA] = []PeerView{{PeerID: peer}}
	c.peers[communityB] = []PeerView{{PeerID: peer}}
	c.chatOutbox = []ChatDelivery{{
		ID: deliveryID, CommunityID: communityA, PeerID: peer, Payload: "CHAT pending", Created: time.Now().Unix(),
	}}

	c.handleMessage(peer, communityB, []byte("DELIVERY_ACK "+deliveryID))
	if len(c.chatOutbox) != 1 {
		t.Fatal("acknowledgement from another community removed the delivery")
	}
	c.handleMessage(peer, communityA, []byte("DELIVERY_ACK "+deliveryID))
	if len(c.chatOutbox) != 0 {
		t.Fatal("acknowledgement in the owning community did not remove the delivery")
	}
}

// TestQueuedDeliveryRequiresCommunityMembership rejects a global relay flag as proof of admission.
func TestQueuedDeliveryRequiresCommunityMembership(t *testing.T) {
	c := newChatDeliveryTestClient(t)
	const communityA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const communityB = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	const peer = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	c.config.Communities = []CommunityConfig{{ID: communityA, Secret: "secret-a"}}
	c.config.ServerURL = ""
	c.relayMode = map[string]map[string]bool{communityB: {peer: true}}
	c.peers[communityB] = []PeerView{{PeerID: peer}}
	c.chatOutbox = []ChatDelivery{{
		ID: strings.Repeat("d", 32), CommunityID: communityA, PeerID: peer, Payload: "CHAT pending", Created: time.Now().Unix(),
	}}

	c.sendPendingChatToPeer(peer)
	if c.chatOutbox[0].LastAttempt != 0 {
		t.Fatal("delivery was attempted while the peer was absent from its community")
	}
}

// TestQueuedDeliveryKeepsRelayFallbackForMember checks that requiring membership
// does not disable the original fallback when the direct connection is absent.
func TestQueuedDeliveryKeepsRelayFallbackForMember(t *testing.T) {
	c := newChatDeliveryTestClient(t)
	const community = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const peer = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	c.peers[community] = []PeerView{{PeerID: peer}}
	c.chatOutbox = []ChatDelivery{{
		ID: strings.Repeat("d", 32), CommunityID: community, PeerID: peer, Payload: "CHAT pending", Created: time.Now().Unix(),
	}}

	// The empty secret stops this test before network I/O, after the sender has
	// selected the due entry and recorded its attempt.
	c.sendPendingChatToPeer(peer)
	if c.chatOutbox[0].LastAttempt == 0 {
		t.Fatal("a current member lost the relay fallback")
	}
}

// TestDeliveryStatusDoesNotCrossCommunities checks that equal delivery IDs in
// different communities cannot make one another look delivered.
func TestDeliveryStatusDoesNotCrossCommunities(t *testing.T) {
	c := newChatDeliveryTestClient(t)
	const communityA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const communityB = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	const peer = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const id = "dddddddddddddddddddddddddddddddd"
	c.peers[communityA] = []PeerView{{PeerID: peer}}
	c.chatOutbox = []ChatDelivery{
		{ID: id, CommunityID: communityA, PeerID: peer, Payload: "CHAT a", Created: time.Now().Unix()},
		{ID: id, CommunityID: communityB, PeerID: peer, Payload: "CHAT b", Created: time.Now().Unix()},
	}
	c.chat[communityA] = []ChatMsg{{CommunityID: communityA, DeliveryID: id, DeliveryStatus: "pending"}}
	c.chat[communityB] = []ChatMsg{{CommunityID: communityB, DeliveryID: id, DeliveryStatus: "pending"}}

	c.acknowledgeChatDelivery(peer, communityA, id)
	if c.chat[communityA][0].DeliveryStatus != "delivered" {
		t.Fatal("owning community was not marked delivered")
	}
	if c.chat[communityB][0].DeliveryStatus != "pending" {
		t.Fatal("another community's delivery was marked delivered")
	}
	if len(c.chatOutbox) != 1 || c.chatOutbox[0].CommunityID != communityB {
		t.Fatal("acknowledgement removed the wrong outbox entry")
	}
}

// TestRestorePendingDeliveriesKeepsCommunityScopedEchoes ensures restart
// recovery does not suppress a second community with the same delivery ID.
func TestRestorePendingDeliveriesKeepsCommunityScopedEchoes(t *testing.T) {
	c := newChatDeliveryTestClient(t)
	const communityA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const communityB = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	const peer = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const id = "dddddddddddddddddddddddddddddddd"
	items := []ChatDelivery{
		{ID: id, CommunityID: communityA, PeerID: peer, Payload: "CHAT a", Created: time.Now().Unix()},
		{ID: id, CommunityID: communityB, PeerID: peer, Payload: "CHAT b", Created: time.Now().Unix()},
	}
	c.restorePendingLocalMessagesLocked(items)
	if len(c.chat[communityA]) != 1 || len(c.chat[communityB]) != 1 {
		t.Fatalf("community-scoped local echoes were lost: %+v", c.chat)
	}
}

// TestBroadcastDeliveryWaitsForEveryRecipient checks that one recipient's
// acknowledgement cannot mark a multi-recipient message as delivered.
func TestBroadcastDeliveryWaitsForEveryRecipient(t *testing.T) {
	c := newChatDeliveryTestClient(t)
	const community = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const peerA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const peerB = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	const id = "dddddddddddddddddddddddddddddddd"
	c.peers[community] = []PeerView{{PeerID: peerA}, {PeerID: peerB}}
	c.chatOutbox = []ChatDelivery{
		{ID: id, CommunityID: community, PeerID: peerA, Payload: "CHAT hello", Created: time.Now().Unix()},
		{ID: id, CommunityID: community, PeerID: peerB, Payload: "CHAT hello", Created: time.Now().Unix()},
	}
	c.chat[community] = []ChatMsg{{CommunityID: community, DeliveryID: id, DeliveryStatus: "pending"}}

	c.acknowledgeChatDelivery(peerA, community, id)
	if len(c.chatOutbox) != 1 || c.chatOutbox[0].PeerID != peerB {
		t.Fatalf("first acknowledgement left the wrong outbox: %+v", c.chatOutbox)
	}
	if got := c.chat[community][0].DeliveryStatus; got != "pending" {
		t.Fatalf("broadcast became %q after only one acknowledgement", got)
	}
	c.acknowledgeChatDelivery(peerB, community, id)
	if len(c.chatOutbox) != 0 {
		t.Fatalf("final acknowledgement left %+v", c.chatOutbox)
	}
	if got := c.chat[community][0].DeliveryStatus; got != "delivered" {
		t.Fatalf("broadcast status = %q, want delivered", got)
	}
}

// TestMutedDeliveryIsAcknowledgedWithoutStorage checks that muting suppresses
// display but does not make the sender retransmit forever.
func TestMutedDeliveryIsAcknowledgedWithoutStorage(t *testing.T) {
	c := newChatDeliveryTestClient(t)
	const community = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const peer = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	c.peers[community] = []PeerView{{PeerID: peer}}
	c.config.Communities = nil
	c.muted = map[string]bool{peer: true}

	c.acceptChatDelivery(peer, community, "dddddddddddddddddddddddddddddddd", []byte("CHAT muted"))
	c.acceptChatDelivery(peer, community, "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", []byte("PM muted"))
	if len(c.chat[community]) != 0 || len(c.pm[peer]) != 0 {
		t.Fatalf("muted messages were stored: chat=%+v pm=%+v", c.chat[community], c.pm[peer])
	}
	if len(c.seenDeliveries) != 2 {
		t.Fatalf("muted deliveries were not recorded: %+v", c.seenDeliveries)
	}
}

// TestDeliveryDeduplicationDoesNotEvictLiveEntries checks that filling the
// bounded deduplication cache cannot make an in-window replay acceptable again.
func TestDeliveryDeduplicationDoesNotEvictLiveEntries(t *testing.T) {
	c := newChatDeliveryTestClient(t)
	const community = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const peer = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	c.peers[community] = []PeerView{{PeerID: peer}}
	c.config.Communities = nil

	const firstID = "dddddddddddddddddddddddddddddddd"
	c.acceptChatDelivery(peer, community, firstID, []byte("CHAT first"))
	firstKey := community + "|" + peer + "|" + firstID
	now := time.Now()
	c.mu.Lock()
	c.seenDeliveries[firstKey] = now
	for i := 0; i < maxSeenDeliveries-1; i++ {
		c.seenDeliveries[fmt.Sprintf("fill-%d", i)] = now.Add(time.Hour)
	}
	c.mu.Unlock()

	// A new unique delivery at the cap must not evict the first entry. The old
	// implementation did exactly that, allowing this replay to be stored twice.
	c.acceptChatDelivery(peer, community, "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", []byte("CHAT new"))
	c.acceptChatDelivery(peer, community, firstID, []byte("CHAT first"))

	c.mu.RLock()
	defer c.mu.RUnlock()
	if got := len(c.chat[community]); got != 1 {
		t.Fatalf("replay after cache saturation stored %d messages, want 1", got)
	}
	if _, ok := c.seenDeliveries[firstKey]; !ok {
		t.Fatal("live deduplication entry was evicted")
	}
}

// TestLoadChatOutboxDropsUnjoinedCommunities checks that restart recovery
// cannot recreate a room or private thread from an old outbox file.
func TestLoadChatOutboxDropsUnjoinedCommunities(t *testing.T) {
	c := newChatDeliveryTestClient(t)
	const joined = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const removed = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	const peer = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	now := time.Now().Unix()
	c.mu.Lock()
	c.config.PersistChatOutbox = true
	c.config.Communities = []CommunityConfig{{ID: joined}}
	c.chatOutbox = []ChatDelivery{
		{ID: strings.Repeat("d", 32), CommunityID: joined, PeerID: peer, Payload: "CHAT kept", Created: now},
		{ID: strings.Repeat("e", 32), CommunityID: joined, PeerID: peer, Payload: "PM kept", Created: now},
		{ID: strings.Repeat("f", 32), CommunityID: removed, PeerID: peer, Payload: "PM removed", Created: now},
	}
	c.mu.Unlock()
	if err := c.persistChatOutbox(); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.chatOutbox = nil
	c.chat = make(map[string][]ChatMsg)
	c.pm = make(map[string][]ChatMsg)
	c.mu.Unlock()

	if err := c.loadChatOutbox(); err != nil {
		t.Fatal(err)
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.chatOutbox) != 2 || c.chatOutbox[0].CommunityID != joined || c.chatOutbox[1].CommunityID != joined {
		t.Fatalf("outbox restore kept the wrong rows: %+v", c.chatOutbox)
	}
	if len(c.chat[joined]) != 1 || len(c.chat[removed]) != 0 {
		t.Fatalf("room echoes were not scoped to joined communities: %+v", c.chat)
	}
	if len(c.pm[peer]) != 1 || c.pm[peer][0].CommunityID != joined {
		t.Fatalf("private echoes were not scoped to joined communities: %+v", c.pm[peer])
	}
}

// TestDeliveryIDCaseCannotBypassDeduplication ensures hex case variants map to
// the same delivery and acknowledgement key.
func TestDeliveryIDCaseCannotBypassDeduplication(t *testing.T) {
	c := newChatDeliveryTestClient(t)
	const community = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const peer = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const id = "dddddddddddddddddddddddddddddddd"
	c.peers[community] = []PeerView{{PeerID: peer}}
	c.config.Communities = nil

	c.acceptChatDelivery(peer, community, id, []byte("CHAT first"))
	upper := strings.ToUpper(id)
	gotID, _, ok := deliveryPayload([]byte("DELIVERY " + upper + "\nCHAT first"))
	if !ok || gotID != id {
		t.Fatalf("uppercase delivery ID parsed as %q, want %q", gotID, id)
	}
	ackID, ok := isDeliveryAck([]byte("DELIVERY_ACK " + upper))
	if !ok || ackID != id {
		t.Fatalf("uppercase acknowledgement parsed as %q, want %q", ackID, id)
	}
	c.handleMessage(peer, community, []byte("DELIVERY "+upper+"\nCHAT first"))
	if got := len(c.chat[community]); got != 1 {
		t.Fatalf("case-variant replay stored %d messages, want 1", got)
	}
}
