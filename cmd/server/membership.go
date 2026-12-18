package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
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
	pub, sig, parsed := parsePeerKey(req.PublicKey, req.Signature)
	if !parsed || !signedPeer(pub, req.CommunityID, req.PeerID, req.Timestamp, []byte(req.Payload), sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	return req.CommunityID, req.PeerID, req.Payload, true
}

// leavePeer removes the peer and, when they were the creator, opens the role.
func (s *Server) leavePeer(cid, peerID string) error {
	c := s.getOrCreate(cid)
	c.mu.Lock()
	// A ban already blocks the peer. Leaving still drops presence and the file
	// index so that member can exit the community from their own client.
	delete(c.peers, peerID)
	blob := c.indexes[peerID]
	delete(c.indexes, peerID)
	delete(c.indexTS, peerID)
	wasCreator := c.creator == peerID
	if wasCreator {
		c.creator = ""
	}
	c.mu.Unlock()
	if len(blob) > 0 {
		s.mu.Lock()
		s.indexBytes -= int64(len(blob))
		if s.indexBytes < 0 {
			s.indexBytes = 0
		}
		s.mu.Unlock()
	}
	if wasCreator {
		if err := s.store.SetCreator(cid, ""); err != nil {
			return err
		}
		log.Printf("creator %s left %s; role is open for /claim", peerID[:8], cid[:8])
	} else {
		log.Printf("peer %s left %s", peerID[:8], cid[:8])
	}
	if err := s.store.DeleteFileIndex(cid, peerID); err != nil {
		log.Printf("index delete %s: %v", cid[:8], err)
	}
	s.publishPeer(c, peerEvent{PeerID: peerID, Online: false})
	return nil
}

// transferCreator gives the creator role to a peer who is present and not banned.
func (s *Server) transferCreator(cid, from, target string) error {
	c := s.getOrCreate(cid)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.creator != from {
		return fmt.Errorf("pas le modérateur")
	}
	if c.banned[target] {
		return fmt.Errorf("pair banni")
	}
	if _, online := c.peers[target]; !online {
		return fmt.Errorf("ce pair n'est pas en ligne")
	}
	c.creator = target
	if err := s.store.SetCreator(cid, target); err != nil {
		c.creator = from
		return err
	}
	log.Printf("creator of %s transferred from %s to %s", cid[:8], from[:8], target[:8])
	return nil
}

// botClaim gives the vacant creator role to the signed peer.
// A community that already has a creator refuses the command.
func (s *Server) botClaim(cid, peerID string) string {
	if !validPeerID(peerID) {
		return "Identité illisible."
	}
	c := s.getOrCreate(cid)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.banned[peerID] {
		return "Tu es banni de cette communauté."
	}
	if c.creator == peerID {
		return "Tu es déjà le modérateur de la communauté."
	}
	if c.creator != "" {
		return "Cette communauté a déjà un modérateur."
	}
	c.creator = peerID
	if err := s.store.SetCreator(cid, peerID); err != nil {
		c.creator = ""
		return "Le rôle n'a pas pu être enregistré. Réessaie."
	}
	log.Printf("creator of %s claimed by %s", cid[:8], peerID[:8])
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
	if cid == "" || peerID == "" || tsStr == "" || sigB64 == "" || pubB64 == "" {
		http.Error(w, "missing params", http.StatusBadRequest)
		return
	}
	var ts int64
	fmt.Sscanf(tsStr, "%d", &ts)
	pub, sig, ok := parsePeerKey(pubB64, sigB64)
	if !ok {
		http.Error(w, "bad public key", http.StatusBadRequest)
		return
	}
	if !s.checkAuthAllowed(w, r, cid) {
		return
	}
	if !signedPeer(pub, cid, peerID, ts, []byte("role"), sig) {
		s.failAuth(w, r, cid)
		return
	}
	s.clearFailures(clientIP(r), cid)
	role := "member"
	if s.isCreator(cid, peerID) {
		role = "creator"
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"role": role})
}
