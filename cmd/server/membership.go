//go:build linux

package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// handleLeave drops the signed peer from the community.
// The creator's departure clears the role so a member can take it with /claim.
func (s *Server) handleLeave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cid, peerID, payload, ok := s.readSignedRole(w, r)
	if !ok {
		return
	}
	if payload != "leave" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := s.leavePeer(cid, peerID); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.clearFailures(clientIP(r), cid)
	w.WriteHeader(http.StatusNoContent)
}

// handleTransfer moves the creator role to a peer who is currently present.
func (s *Server) handleTransfer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cid, peerID, payload, ok := s.readSignedRole(w, r)
	if !ok {
		return
	}
	target, found := strings.CutPrefix(payload, "transfer|")
	if !found || !validPeerID(target) || target == peerID {
		http.Error(w, "pair invalide", http.StatusBadRequest)
		return
	}
	if err := s.transferCreator(cid, peerID, target); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	s.clearFailures(clientIP(r), cid)
	w.WriteHeader(http.StatusNoContent)
}

// readSignedRole checks a role action and returns the community, the peer, and the signed payload.
func (s *Server) readSignedRole(w http.ResponseWriter, r *http.Request) (cid, peerID, payload string, ok bool) {
	var req struct {
		CommunityID string `json:"community_id"`
		PeerID      string `json:"peer_id"`
		Payload     string `json:"payload"`
		Timestamp   int64  `json:"timestamp"`
		Signature   string `json:"signature"`
		PublicKey   string `json:"public_key"`
	}
	if err := decodeCappedJSON(r, 8192, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if !validPeerID(req.PeerID) || len(req.Payload) > 160 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	// Leaving remains available to banned or expired peers. Other role actions
	// must honor an active authentication lockout before verifying the signature.
	if req.Payload != "leave" && !s.checkAuthAllowed(w, r, req.CommunityID) {
		return
	}
	pub, sig, parsed := parsePeerKey(req.PublicKey, req.Signature)
	if !parsed || !signedPeer(pub, req.CommunityID, req.PeerID, req.Timestamp, []byte(req.Payload), sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	return req.CommunityID, req.PeerID, req.Payload, true
}

// leavePeer removes the peer and, when they were the creator, opens the role.
// The server lock is taken before the community lock, matching index writes.
// Persistent role/index changes and the in-memory deletion are serialized so a
// concurrent rejoin cannot upload an index that this departure then deletes.
// An inactive community is read into a private value: even a failed leave cannot
// publish it, and a successful leave after a restart need not activate it.
func (s *Server) leavePeer(cid, peerID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.communities[cid]
	if c != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
	}
	persisted, err := s.readCommunity(cid)
	if err != nil {
		return err
	}
	// The storage transaction conditions the role change on the persisted
	// creator. The cached value is only a hint: another process may have
	// transferred the role since this community was loaded.
	expectedCreator := ""
	if persisted.creator == peerID {
		expectedCreator = persisted.creator
	}
	// The storage transaction makes the role change and index deletion atomic.
	// A failure therefore cannot leave the database creator empty while memory
	// still says the departing peer is the creator.
	if err := s.store.LeavePeer(cid, peerID, expectedCreator); err != nil {
		return err
	}
	wasCreator := expectedCreator != ""
	if c != nil {
		if wasCreator {
			c.creator = ""
		}
		blob := c.indexes[peerID]
		delete(c.peers, peerID)
		delete(c.signals, peerID)
		removeVoicePeerLocked(c, peerID)
		forgetClaimAnnounceLocked(c, peerID)
		delete(c.indexes, peerID)
		delete(c.indexTS, peerID)
		s.indexBytes -= int64(len(blob))
		if s.indexBytes < 0 {
			s.indexBytes = 0
		}
		s.publishPeerLocked(c, peerEvent{PeerID: peerID, Online: false})
	}
	if wasCreator {
		log.Printf("creator %s left %s; role is open for /claim", shortID(peerID), shortID(cid))
	} else {
		log.Printf("peer %s left %s", shortID(peerID), shortID(cid))
	}
	return nil
}

// transferCreator gives the creator role to a peer who is present and not banned.
func (s *Server) transferCreator(cid, from, target string) error {
	// A transfer requires a current creator and present target. If the community
	// is not already active, fail without loading it merely to reject the request.
	c := s.existingCommunity(cid)
	if c == nil {
		return errors.New("not a current member")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	creator := s.creatorLocked(c, cid)
	if creator != from {
		return fmt.Errorf("pas le modérateur")
	}
	now := time.Now().Unix()
	if c.banned[from] || !peerPresenceCurrent(c.peers[from], now) {
		return fmt.Errorf("le modérateur n'est pas présent")
	}
	if c.banned[target] {
		return fmt.Errorf("pair banni")
	}
	if !peerPresenceCurrent(c.peers[target], now) {
		return fmt.Errorf("ce pair n'est pas en ligne")
	}
	// Condition the persisted update on the role that was checked above. A
	// concurrent transfer in another process therefore cannot be overwritten
	// by this request. Publish the in-memory value only after the update wins.
	if err := s.store.SetCreatorExpected(cid, from, target); err != nil {
		return err
	}
	c.creator = target
	log.Printf("creator of %s transferred from %s to %s", shortID(cid), shortID(from), shortID(target))
	return nil
}

// botClaim gives the vacant creator role to the signed peer.
// A community that already has a creator refuses the command.
func (s *Server) botClaim(cid, peerID string) string {
	if !validPeerID(peerID) {
		return "Identité illisible."
	}
	c, err := s.loadCommunity(cid)
	if err != nil {
		return "Communauté indisponible. Réessaie."
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.banned[peerID] {
		return "Tu es banni de cette communauté."
	}
	creator := s.creatorLocked(c, cid)
	if creator == peerID {
		return "Tu es déjà le modérateur de la communauté."
	}
	if creator != "" {
		return "Cette communauté a déjà un modérateur."
	}
	if !peerPresenceCurrent(c.peers[peerID], time.Now().Unix()) {
		return "Tu n'es plus présent dans cette communauté."
	}
	// A first claim is accepted only while the persisted role is still empty.
	// This prevents two processes from both observing a vacant role and then
	// overwriting one another's moderator.
	if err := s.store.SetCreatorExpected(cid, "", peerID); err != nil {
		return "Le rôle n'a pas pu être enregistré. Réessaie."
	}
	c.creator = peerID
	log.Printf("creator of %s claimed by %s", shortID(cid), shortID(peerID))
	return "Tu es maintenant le modérateur de la communauté. Les actions de modération sont disponibles."
}

// handleRole returns the moderator role of one community.
// The read is signed with payload "role", and the claimed peer id must match the key.
func (s *Server) handleRole(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cid := q.Get("community_id")
	peerID := q.Get("peer_id")
	tsStr := q.Get("timestamp")
	sigB64 := q.Get("signature")
	pubB64 := q.Get("public_key")
	communitySigB64 := q.Get("community_signature")
	if cid == "" || peerID == "" || tsStr == "" || sigB64 == "" || pubB64 == "" || communitySigB64 == "" {
		http.Error(w, "missing params", http.StatusBadRequest)
		return
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		http.Error(w, "bad timestamp", http.StatusBadRequest)
		return
	}
	pub, sig, ok := parsePeerKey(pubB64, sigB64)
	if !ok {
		http.Error(w, "bad public key or signature", http.StatusBadRequest)
		return
	}
	communitySig, err := base64.StdEncoding.DecodeString(communitySigB64)
	if err != nil {
		http.Error(w, "bad community signature", http.StatusBadRequest)
		return
	}
	c, ok := s.authorizeCommunityRead(w, r, cid, peerID, ts, []byte("role"), sig, communitySig, pub)
	if !ok {
		return
	}
	c.mu.RLock()
	if reason, status := s.admissionErrorLocked(c, peerID, time.Now().Unix()); status != 0 {
		c.mu.RUnlock()
		http.Error(w, reason, status)
		return
	}
	role := "member"
	if s.creatorLocked(c, cid) == peerID {
		role = "creator"
	}
	c.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"role": role})
}
