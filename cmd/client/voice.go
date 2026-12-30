package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	clientapi "f2f/internal/client"
	"f2f/internal/protocol"
)

const (
	// voiceClientPollInterval is short enough for WebRTC control messages while
	// remaining gentle on shared hosting.
	voiceClientPollInterval = 2 * time.Second
	// voiceClientQueueCap bounds decrypted messages waiting for the browser.
	voiceClientQueueCap = 64
	// voiceClientSequenceCap bounds per-call sequence and replay state.
	voiceClientSequenceCap = 4096
	// voiceClientSequenceWindow bounds remembered sequence numbers for one
	// directed call while still allowing out-of-order ICE candidates.
	voiceClientSequenceWindow = 128
	// voiceClientSequenceRetention keeps sequence state for an entire call and
	// for delayed retries without allowing an unbounded map to grow.
	voiceClientSequenceRetention = 24 * time.Hour
)

var (
	errVoiceClientStateFull = errors.New("voice client state is full")
	errVoiceClientSequence  = errors.New("voice message sequence is stale")
)

// voiceBrowserEvent associates a decrypted message with a local cursor. The
// cursor lets the browser resume without losing messages when a poll fails.
type voiceBrowserEvent struct {
	ID      uint64                `json:"id"`
	Message protocol.VoiceMessage `json:"message"`
}

// voiceBrowserSignalPage is one cursor-based page of decrypted messages.
type voiceBrowserSignalPage struct {
	CommunityID string              `json:"community_id"`
	Revision    uint64              `json:"revision"`
	Reset       bool                `json:"reset,omitempty"`
	Messages    []voiceBrowserEvent `json:"messages"`
}

// voiceSequenceState records the last accepted or allocated sequence for one
// directed call and community.
type voiceSequenceState struct {
	Last    uint64
	Updated time.Time
	// Seen contains incoming sequence numbers already accepted for this call.
	// It is nil for outgoing allocation state.
	Seen map[uint64]struct{}
}

// voiceBrowserSignalRequest is the plaintext message accepted from the local
// browser. The Go client supplies identity, version, timestamp, and sequence.
type voiceBrowserSignalRequest struct {
	CommunityID string          `json:"community_id"`
	To          string          `json:"to"`
	Scope       string          `json:"scope"`
	CallID      string          `json:"call_id"`
	Type        string          `json:"type"`
	Payload     json.RawMessage `json:"payload,omitempty"`
}

// voiceBrowserRoomRequest is a local join or leave request for the room roster.
type voiceBrowserRoomRequest struct {
	CommunityID string `json:"community_id"`
	Action      string `json:"action"`
}

// voiceClientState holds ephemeral voice metadata and decrypted browser
// messages. It is separate from c.mu; lock order is always c.mu before
// voice.mu when both are needed. No call or signaling payload is persisted.
type voiceClientState struct {
	mu        sync.RWMutex
	metadata  string
	pending   map[string][]voiceBrowserEvent
	revisions map[string]uint64
	sequences map[string]voiceSequenceState
	rooms     map[string]clientapi.VoiceRoom
	pollBusy  map[string]bool
}

// cloneVoiceMessage deep-copies the variable-length payload of a message.
func cloneVoiceMessage(in protocol.VoiceMessage) protocol.VoiceMessage {
	out := in
	out.Payload = append(json.RawMessage(nil), in.Payload...)
	return out
}

// cloneVoiceBrowserEvent deep-copies an event before it crosses a local API or
// is stored in the bounded queue.
func cloneVoiceBrowserEvent(in voiceBrowserEvent) voiceBrowserEvent {
	in.Message = cloneVoiceMessage(in.Message)
	return in
}

// cloneVoiceRoom deep-copies a roster snapshot before publishing it.
func cloneVoiceRoom(in clientapi.VoiceRoom) clientapi.VoiceRoom {
	out := in
	out.Members = append([]clientapi.VoiceRoomMember(nil), in.Members...)
	return out
}

// voiceSequenceKey returns an unambiguous key for one directed call sequence.
// Identifiers and scopes cannot contain the NUL separator.
func voiceSequenceKey(communityID, direction, from, to, scope, callID string) string {
	return communityID + "\x00" + direction + "\x00" + from + "\x00" + to + "\x00" + scope + "\x00" + callID
}

// pruneVoiceSequencesLocked removes sequence state older than the retention
// window. The caller holds voice.mu for writing.
func (v *voiceClientState) pruneVoiceSequencesLocked(now time.Time) {
	cutoff := now.Add(-voiceClientSequenceRetention)
	for key, state := range v.sequences {
		if state.Updated.Before(cutoff) {
			delete(v.sequences, key)
		}
	}
}

// nextVoiceSequenceLocked allocates the next outgoing sequence for a call. A
// full cache refuses new calls rather than evicting live replay protection.
// The caller holds voice.mu for writing.
func (v *voiceClientState) nextVoiceSequenceLocked(key string, now time.Time) (uint64, error) {
	v.ensureVoiceClientStateLocked()
	v.pruneVoiceSequencesLocked(now)
	state, exists := v.sequences[key]
	if !exists && len(v.sequences) >= voiceClientSequenceCap {
		return 0, errVoiceClientStateFull
	}
	if state.Last == ^uint64(0) {
		return 0, errVoiceClientStateFull
	}
	state.Last++
	state.Updated = now
	v.sequences[key] = state
	return state.Last, nil
}

// acceptVoiceSequenceLocked accepts an incoming sequence once and rejects
// duplicates. Older but previously unseen sequences are accepted so concurrent
// ICE candidates can arrive out of order; the bounded Seen window prevents an
// unbounded replay cache. The caller holds voice.mu for writing.
func (v *voiceClientState) acceptVoiceSequenceLocked(key string, sequence uint64, now time.Time) error {
	if sequence == 0 {
		return errVoiceClientSequence
	}
	v.ensureVoiceClientStateLocked()
	v.pruneVoiceSequencesLocked(now)
	state, exists := v.sequences[key]
	if !exists && len(v.sequences) >= voiceClientSequenceCap {
		return errVoiceClientStateFull
	}
	if state.Seen == nil {
		state.Seen = make(map[uint64]struct{})
	}
	if _, duplicate := state.Seen[sequence]; duplicate {
		return errVoiceClientSequence
	}
	if len(state.Seen) >= voiceClientSequenceWindow {
		return errVoiceClientStateFull
	}
	state.Seen[sequence] = struct{}{}
	if sequence > state.Last {
		state.Last = sequence
	}
	state.Updated = now
	v.sequences[key] = state
	return nil
}

// enqueueVoiceEventLocked appends one decrypted message and drops only the
// oldest browser event when the bounded queue is full. The page reset flag
// tells the browser to reconcile instead of silently missing call state.
// The caller holds voice.mu for writing.
func (v *voiceClientState) enqueueVoiceEventLocked(communityID string, message protocol.VoiceMessage) (uint64, error) {
	v.ensureVoiceClientStateLocked()
	revision := v.revisions[communityID]
	if revision == ^uint64(0) {
		return 0, errVoiceClientStateFull
	}
	revision++
	log := v.pending[communityID]
	if len(log) >= voiceClientQueueCap {
		log = append([]voiceBrowserEvent(nil), log[1:]...)
	}
	log = append(log, voiceBrowserEvent{ID: revision, Message: cloneVoiceMessage(message)})
	v.pending[communityID] = log
	v.revisions[communityID] = revision
	return revision, nil
}

// voicePageLocked returns messages after a browser cursor. If old events were
// dropped or the cursor belongs to another generation, Reset asks the browser
// to rebuild its call state and returns the retained events as a fresh page.
// The caller holds voice.mu for reading.
func (v *voiceClientState) voicePageLocked(communityID string, after uint64) voiceBrowserSignalPage {
	page := voiceBrowserSignalPage{
		CommunityID: communityID,
		Revision:    v.revisions[communityID],
		Messages:    []voiceBrowserEvent{},
	}
	log := v.pending[communityID]
	reset := after > page.Revision || (len(log) > 0 && after < log[0].ID-1)
	if reset {
		page.Reset = true
	}
	for _, event := range log {
		if reset || event.ID > after {
			page.Messages = append(page.Messages, cloneVoiceBrowserEvent(event))
		}
	}
	return page
}

// clearVoiceCommunity removes all ephemeral state for one departed community.
// pollBusy is intentionally retained until the in-flight request finishes so a
// leave/rejoin cannot start a second concurrent inbox drain.
func (c *Client) clearVoiceCommunity(communityID string) {
	c.voice.mu.Lock()
	delete(c.voice.pending, communityID)
	delete(c.voice.revisions, communityID)
	delete(c.voice.rooms, communityID)
	prefix := communityID + "\x00"
	for key := range c.voice.sequences {
		if strings.HasPrefix(key, prefix) {
			delete(c.voice.sequences, key)
		}
	}
	c.voice.mu.Unlock()
}

// setVoiceMetadata records the server's roster policy. Older servers do not
// send the field, while an invalid value must fail closed to client-only mode.
func (c *Client) setVoiceMetadata(mode string) {
	mode = voiceMetadataOrHybrid(mode)
	c.voice.mu.Lock()
	c.voice.metadata = mode
	c.voice.mu.Unlock()
}

// voiceMetadataSnapshot returns the normalized roster policy.
func (c *Client) voiceMetadataSnapshot() string {
	c.voice.mu.RLock()
	mode := c.voice.metadata
	c.voice.mu.RUnlock()
	return voiceMetadataOrHybrid(mode)
}

// voiceConfigSnapshot returns a consistent, deep-copied browser configuration.
// TURN credentials are returned only through the authenticated local route;
// community secrets and the peer private key are never part of this snapshot.
func (c *Client) voiceConfigSnapshot() (string, []VoiceICEServer) {
	c.mu.RLock()
	servers := copyVoiceICEServers(c.config.VoiceICEServers)
	c.mu.RUnlock()
	return c.voiceMetadataSnapshot(), servers
}

// handleVoiceConfig serves the optional WebRTC ICE configuration to the local
// interface. handleUI performs the UI token check before dispatching here.
func (c *Client) handleVoiceConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	metadata, servers := c.voiceConfigSnapshot()
	if servers == nil {
		servers = []VoiceICEServer{}
	}
	writeVoiceJSON(w, http.StatusOK, map[string]any{
		"voice_room_metadata": metadata,
		"voice_ice_servers":   servers,
	})
}

// writeVoiceJSON writes one bounded local JSON response without caching.
func writeVoiceJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// voiceCommunityQuery accepts the community query used by the browser API.
func voiceCommunityQuery(r *http.Request) string {
	community := r.URL.Query().Get("community")
	if community == "" {
		community = r.URL.Query().Get("community_id")
	}
	return community
}

// writeVoiceUpstreamError preserves a server HTTP status when one is available
// and otherwise reports a bad gateway to the local browser.
func writeVoiceUpstreamError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	if code, ok := clientapi.HTTPStatus(err); ok {
		status = code
	}
	http.Error(w, err.Error(), status)
}

// handleVoiceSignals dispatches cursor reads and plaintext browser sends.
func (c *Client) handleVoiceSignals(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		c.handleVoiceSignalPage(w, r)
	case http.MethodPost:
		c.handleVoiceSignalSend(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleVoiceSignalPage returns decrypted messages after the requested cursor.
func (c *Client) handleVoiceSignalPage(w http.ResponseWriter, r *http.Request) {
	communityID := voiceCommunityQuery(r)
	if !protocol.ValidCommunityID(communityID) {
		http.Error(w, "invalid community", http.StatusBadRequest)
		return
	}
	var after uint64
	if raw := r.URL.Query().Get("after"); raw != "" {
		value, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			http.Error(w, "invalid cursor", http.StatusBadRequest)
			return
		}
		after = value
	}
	c.mu.RLock()
	if _, joined := c.communityByID(communityID); !joined {
		c.mu.RUnlock()
		http.Error(w, "community is not joined", http.StatusNotFound)
		return
	}
	c.voice.mu.RLock()
	page := c.voice.voicePageLocked(communityID, after)
	c.voice.mu.RUnlock()
	c.mu.RUnlock()
	writeVoiceJSON(w, http.StatusOK, page)
}

// handleVoiceSignalSend encrypts and sends one browser control message. The
// browser cannot choose the sender, version, timestamp, or sequence number.
func (c *Client) handleVoiceSignalSend(w http.ResponseWriter, r *http.Request) {
	var req voiceBrowserSignalRequest
	if err := decodeJSON(r, protocol.VoiceMaxMessageBytes, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	c.mu.Lock()
	comm, joined := c.communityByID(req.CommunityID)
	if !joined || c.identity == nil || comm.Secret == "" {
		c.mu.Unlock()
		http.Error(w, "community is not joined", http.StatusNotFound)
		return
	}
	server := c.config.ServerURL
	generation := c.configGeneration
	id := c.identity
	message := protocol.NewVoiceMessage(req.Type, comm.ID, req.Scope, id.ID, req.To, req.CallID, 1, req.Payload)
	if err := message.Validate(); err != nil {
		c.mu.Unlock()
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	key := voiceSequenceKey(comm.ID, "out", id.ID, req.To, req.Scope, req.CallID)
	c.voice.mu.Lock()
	sequence, err := c.voice.nextVoiceSequenceLocked(key, time.Now())
	if err != nil {
		c.voice.mu.Unlock()
		c.mu.Unlock()
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return
	}
	message.Sequence = sequence
	message.IssuedAt = time.Now().Unix()
	c.voice.mu.Unlock()
	c.mu.Unlock()

	payload, err := clientapi.EncryptVoiceMessage(comm.ID, comm.Secret, id, message)
	if err == nil {
		err = clientapi.SendVoicePayload(server, comm.ID, req.To, payload, id)
	}
	if err != nil {
		writeVoiceUpstreamError(w, err)
		return
	}
	c.mu.RLock()
	current := c.communityRequestCurrentLocked(comm, server, generation)
	c.mu.RUnlock()
	if !current {
		http.Error(w, "community configuration changed", http.StatusConflict)
		return
	}
	writeVoiceJSON(w, http.StatusOK, map[string]any{"sequence": sequence})
}

// handleVoiceRoom dispatches roster reads and join/leave actions.
func (c *Client) handleVoiceRoom(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		c.handleVoiceRoomGet(w, r)
	case http.MethodPost:
		c.handleVoiceRoomPost(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleVoiceRoomGet returns the latest cached roster snapshot. The background
// poll refreshes it; client-only mode never exposes a server roster route.
func (c *Client) handleVoiceRoomGet(w http.ResponseWriter, r *http.Request) {
	communityID := voiceCommunityQuery(r)
	if !protocol.ValidCommunityID(communityID) {
		http.Error(w, "invalid community", http.StatusBadRequest)
		return
	}
	c.mu.RLock()
	if _, joined := c.communityByID(communityID); !joined {
		c.mu.RUnlock()
		http.Error(w, "community is not joined", http.StatusNotFound)
		return
	}
	c.voice.mu.RLock()
	mode := voiceMetadataOrHybrid(c.voice.metadata)
	room, ok := c.voice.rooms[communityID]
	c.voice.mu.RUnlock()
	c.mu.RUnlock()
	if mode == protocol.VoiceMetadataClient {
		http.NotFound(w, r)
		return
	}
	if !ok {
		room = clientapi.VoiceRoom{Members: []clientapi.VoiceRoomMember{}}
	}
	room = cloneVoiceRoom(room)
	if room.Members == nil {
		room.Members = []clientapi.VoiceRoomMember{}
	}
	writeVoiceJSON(w, http.StatusOK, map[string]any{
		"revision": room.Revision,
		"members":  room.Members,
		"call_id":  protocol.VoiceRoomCallID(communityID),
	})
}

// handleVoiceRoomPost joins or leaves the server roster for a current community.
func (c *Client) handleVoiceRoomPost(w http.ResponseWriter, r *http.Request) {
	var req voiceBrowserRoomRequest
	if err := decodeJSON(r, 8192, &req); err != nil || (req.Action != "join" && req.Action != "leave") {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if c.voiceMetadataSnapshot() == protocol.VoiceMetadataClient {
		http.NotFound(w, r)
		return
	}
	c.mu.Lock()
	comm, joined := c.communityByID(req.CommunityID)
	if !joined || c.identity == nil {
		c.mu.Unlock()
		http.Error(w, "community is not joined", http.StatusNotFound)
		return
	}
	server := c.config.ServerURL
	generation := c.configGeneration
	id := c.identity
	c.mu.Unlock()

	revision, err := clientapi.SetVoiceRoom(server, comm.ID, req.Action, id)
	if err != nil {
		writeVoiceUpstreamError(w, err)
		return
	}
	c.mu.Lock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		c.mu.Unlock()
		http.Error(w, "community configuration changed", http.StatusConflict)
		return
	}
	c.voice.mu.Lock()
	c.voice.ensureVoiceClientStateLocked()
	room := c.voice.rooms[comm.ID]
	room.Revision = revision
	c.voice.rooms[comm.ID] = room
	c.voice.mu.Unlock()
	c.mu.Unlock()
	writeVoiceJSON(w, http.StatusOK, map[string]any{
		"revision": revision,
		"call_id":  protocol.VoiceRoomCallID(comm.ID),
	})
}

// acceptVoiceMessage validates the configuration generation and sequence before
// publishing one decrypted message to the local browser queue.
func (c *Client) acceptVoiceMessage(comm CommunityConfig, server string, generation uint64, message protocol.VoiceMessage) {
	c.mu.Lock()
	if !c.communityRequestCurrentLocked(comm, server, generation) || c.identity == nil || message.To != c.identity.ID {
		c.mu.Unlock()
		return
	}
	c.voice.mu.Lock()
	key := voiceSequenceKey(comm.ID, "in", message.From, message.To, message.Scope, message.CallID)
	if err := c.voice.acceptVoiceSequenceLocked(key, message.Sequence, time.Now()); err != nil {
		c.voice.mu.Unlock()
		c.mu.Unlock()
		return
	}
	_, _ = c.voice.enqueueVoiceEventLocked(comm.ID, message)
	c.voice.mu.Unlock()
	c.mu.Unlock()
}

// acceptVoiceRoom publishes a roster snapshot only while its configuration and
// server-side metadata mode are still current.
func (c *Client) acceptVoiceRoom(comm CommunityConfig, server string, generation uint64, room clientapi.VoiceRoom) {
	c.mu.Lock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		c.mu.Unlock()
		return
	}
	c.voice.mu.Lock()
	if voiceMetadataOrHybrid(c.voice.metadata) == protocol.VoiceMetadataClient {
		c.voice.mu.Unlock()
		c.mu.Unlock()
		return
	}
	c.voice.ensureVoiceClientStateLocked()
	c.voice.rooms[comm.ID] = cloneVoiceRoom(room)
	c.voice.mu.Unlock()
	c.mu.Unlock()
}

// finishVoicePoll releases the per-community busy flag in the same lock order
// used when starting a poll.
func (c *Client) finishVoicePoll(communityID string) {
	c.mu.Lock()
	c.voice.mu.Lock()
	delete(c.voice.pollBusy, communityID)
	c.voice.mu.Unlock()
	c.mu.Unlock()
}

// pollVoiceCommunityForConfig drains one community's voice inbox and roster
// without holding locks during network I/O. Late responses are checked against
// the configuration that started the request before any state is published.
func (c *Client) pollVoiceCommunityForConfig(comm CommunityConfig, server string, generation uint64) {
	c.mu.Lock()
	if !c.communityRequestCurrentLocked(comm, server, generation) || c.identity == nil {
		c.mu.Unlock()
		return
	}
	c.voice.mu.Lock()
	if c.voice.pollBusy[comm.ID] {
		c.voice.mu.Unlock()
		c.mu.Unlock()
		return
	}
	c.voice.ensureVoiceClientStateLocked()
	c.voice.pollBusy[comm.ID] = true
	id := c.identity
	c.voice.mu.Unlock()
	c.mu.Unlock()
	defer c.finishVoicePoll(comm.ID)

	signals, err := clientapi.PollVoiceSignals(server, comm.ID, id, comm.Secret)
	if err == nil {
		for _, signal := range signals {
			message, decryptErr := clientapi.DecryptVoiceSignal(comm.ID, comm.Secret, id, signal)
			if decryptErr != nil {
				continue
			}
			c.acceptVoiceMessage(comm, server, generation, message)
		}
	}
	if c.voiceMetadataSnapshot() == protocol.VoiceMetadataClient {
		return
	}
	room, roomErr := clientapi.GetVoiceRoom(server, comm.ID, id, comm.Secret)
	if roomErr == nil {
		c.acceptVoiceRoom(comm, server, generation, room)
	}
}

// pollVoiceCommunities snapshots the current configuration once, then polls
// each joined community without allowing a late response into a new scope.
func (c *Client) pollVoiceCommunities() {
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	generation := c.configGeneration
	c.mu.RUnlock()
	for _, comm := range comms {
		if comm.ID == "" || comm.Secret == "" {
			continue
		}
		c.pollVoiceCommunityForConfig(comm, server, generation)
	}
}

// voiceLoop polls voice signaling independently from text relay traffic.
func (c *Client) voiceLoop() {
	ticker := time.NewTicker(voiceClientPollInterval)
	defer ticker.Stop()
	c.pollVoiceCommunities()
	for range ticker.C {
		c.pollVoiceCommunities()
	}
}

// ensureVoiceClientState initializes maps used by focused tests and zero-value
// clients. Production clients also benefit from lazy initialization on first
// use, so this helper is intentionally small and side-effect free under lock.
func (v *voiceClientState) ensureVoiceClientStateLocked() {
	if v.pending == nil {
		v.pending = make(map[string][]voiceBrowserEvent)
	}
	if v.revisions == nil {
		v.revisions = make(map[string]uint64)
	}
	if v.sequences == nil {
		v.sequences = make(map[string]voiceSequenceState)
	}
	if v.rooms == nil {
		v.rooms = make(map[string]clientapi.VoiceRoom)
	}
	if v.pollBusy == nil {
		v.pollBusy = make(map[string]bool)
	}
}
