package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"os"
	"strings"
	"time"

	"f2f/internal/client"
	"f2f/internal/imageutil"
	"f2f/internal/protocol"
	"f2f/internal/session"
)

// peerProfile is the display text, picture and reception warnings last
// received for one member. Seen orders eviction. The picture is a small JPEG
// or PNG data URL.
type peerProfile struct {
	Name                string `json:"name,omitempty"`
	Avatar              string `json:"avatar,omitempty"`
	Description         string `json:"description,omitempty"`
	NameHostile         bool   `json:"name_hostile,omitempty"`
	PresenceNameHostile bool   `json:"presence_name_hostile,omitempty"`
	DescriptionHostile  bool   `json:"description_hostile,omitempty"`
	Seen                int64  `json:"seen,omitempty"`
}

// profileGap is the shortest pause between accepted profile updates from one
// peer. Picture decoding makes a faster repeat expensive. Avatar propagation
// also uses it as a quiet period: a changed avatar is sent only after this long
// without another avatar change.
const profileGap = 30 * time.Second

// profileBookCap is how many members this client remembers after they leave.
// Online members are kept in preference when the book is over the cap.
const profileBookCap = 128

// maxProfilePayload is the largest PROFILE body accepted before decoding.
// It leaves room for a reduced picture and a bounded description.
const maxProfilePayload = 64 << 10

// maxProfileDescriptionRunes and maxProfileDescriptionLines keep the local
// validation tests and callers tied to the protocol's profile text policy.
const (
	maxProfileDescriptionRunes = protocol.MaxProfileDescriptionRunes
	maxProfileDescriptionLines = protocol.MaxProfileDescriptionLines
)

// avatarDataMax is the largest data URL stored for a profile picture.
const avatarDataMax = 48 << 10

// cleanProfileDescription normalizes and validates a local profile description.
// Receiving-side truncation and the hostile flag are handled separately by
// protocol.SanitizeProfileDescription.
func cleanProfileDescription(s string) (string, bool) {
	return protocol.CleanProfileDescription(s)
}

// loadProfiles restores names and pictures from the last run.
// A missing file means this client has not received a profile yet.
// A picture that is not a small JPEG or PNG is dropped. The current file is
// partitioned by community. An older peer-only file is deliberately not
// imported: it cannot be attributed to one community without mixing data.
func (c *Client) loadProfiles() {
	b, err := os.ReadFile(statePath("f2f-profiles.json"))
	if err != nil {
		return
	}
	var raw map[string]map[string]peerProfile
	if json.Unmarshal(b, &raw) != nil || raw == nil {
		return
	}
	clean := make(map[string]map[string]peerProfile, len(raw))
	for communityID, profiles := range raw {
		if communityID == "" || strings.ContainsAny(communityID, "\r\n|") {
			continue
		}
		kept := make(map[string]peerProfile, len(profiles))
		for id, p := range profiles {
			if !validHexID(id) {
				continue
			}
			name, nameConforming := protocol.SanitizeNickname(p.Name)
			p.NameHostile = p.NameHostile || !nameConforming
			if !avatarFits(p.Avatar) {
				p.Avatar = ""
			}
			description, descriptionConforming := protocol.SanitizeProfileDescription(p.Description)
			p.DescriptionHostile = p.DescriptionHostile || !descriptionConforming
			p.Name = name
			p.Description = description
			if name == "" && p.Avatar == "" && p.Description == "" && !p.NameHostile && !p.PresenceNameHostile && !p.DescriptionHostile {
				continue
			}
			kept[id] = p
		}
		if len(kept) > 0 {
			clean[communityID] = kept
		}
	}
	c.mu.Lock()
	c.profiles = clean
	c.evictProfilesLocked()
	c.mu.Unlock()
}

// saveProfiles writes the profile book.
// The file holds display text, pictures and reception warnings, not secrets.
// The mode is 0600.
func (c *Client) saveProfiles() {
	c.mu.RLock()
	b, err := json.Marshal(c.profiles)
	c.mu.RUnlock()
	if err != nil {
		return
	}
	if err := os.WriteFile(statePath("f2f-profiles.json"), b, 0600); err != nil {
		log.Printf("save profiles: %v", err)
	}
}

// notePresenceProfile remembers a signed nickname in one community.
// The caller holds c.mu. Receiving-side names are sanitized and truncated;
// PresenceNameHostile is kept separate from a PROFILE name warning so a valid
// presence cannot erase a hostile PROFILE update. An empty, conforming name
// clears only the name and leaves other profile data. The return value is true
// when the book changed and should be saved.
func (c *Client) notePresenceProfile(peerID, communityID, name string) bool {
	if !validHexID(peerID) || communityID == "" || c.identity == nil || peerID == c.identity.ID {
		return false
	}
	clean, conforming := protocol.SanitizeNickname(name)
	if c.profiles == nil {
		c.profiles = map[string]map[string]peerProfile{}
	}
	profiles := c.profiles[communityID]
	if profiles == nil {
		profiles = map[string]peerProfile{}
		c.profiles[communityID] = profiles
	}
	prev := profiles[peerID]
	prev.Seen = time.Now().Unix()
	previousPresenceHostile := prev.PresenceNameHostile
	prev.PresenceNameHostile = !conforming
	hasOther := prev.Avatar != "" || prev.Description != "" || prev.DescriptionHostile || prev.NameHostile
	if prev.Name == clean && previousPresenceHostile == prev.PresenceNameHostile && (clean != "" || hasOther || prev.PresenceNameHostile) {
		profiles[peerID] = prev
		return false
	}
	if clean == "" && !hasOther && !prev.PresenceNameHostile {
		delete(profiles, peerID)
		if len(profiles) == 0 {
			delete(c.profiles, communityID)
		}
		changed := prev.Name != "" || previousPresenceHostile || prev.NameHostile || prev.DescriptionHostile
		if changed {
			// Removing the last visible value or warning must invalidate the
			// page's cached profile revision just like an insertion or update.
			c.profileRev++
		}
		return changed
	}
	prev.Name = clean
	profiles[peerID] = prev
	c.profileRev++
	c.evictProfilesLocked()
	return true
}

// evictProfilesLocked drops the oldest offline profiles past profileBookCap.
// The caller holds c.mu. Online members are removed only when every entry is online.
// The cap is global, but membership and eviction decisions stay community-scoped.
func (c *Client) evictProfilesLocked() {
	online := map[string]map[string]bool{}
	for communityID, list := range c.peers {
		online[communityID] = map[string]bool{}
		for _, p := range list {
			online[communityID][p.PeerID] = true
		}
	}
	total := 0
	for _, profiles := range c.profiles {
		total += len(profiles)
	}
	for total > profileBookCap {
		dropCommunity, dropPeer := "", ""
		oldest := int64(1<<63 - 1)
		fallbackCommunity, fallbackPeer := "", ""
		fallbackSeen := oldest
		for communityID, profiles := range c.profiles {
			for id, p := range profiles {
				if p.Seen < fallbackSeen {
					fallbackSeen = p.Seen
					fallbackCommunity, fallbackPeer = communityID, id
				}
				if online[communityID][id] {
					continue
				}
				if p.Seen < oldest {
					oldest = p.Seen
					dropCommunity, dropPeer = communityID, id
				}
			}
		}
		if dropCommunity == "" {
			dropCommunity, dropPeer = fallbackCommunity, fallbackPeer
		}
		if dropCommunity == "" {
			return
		}
		delete(c.profiles[dropCommunity], dropPeer)
		if len(c.profiles[dropCommunity]) == 0 {
			delete(c.profiles, dropCommunity)
		}
		total--
	}
}

// beginProfile reports whether this peer may update a profile now in one
// community. The clock moves even when the picture is later refused, so a
// flood of bad images is decoded at most once per profileGap.
func (c *Client) beginProfile(from, communityID string) bool {
	return c.beginProfileForSession(from, communityID, nil)
}

// beginProfileForSession also binds the rate-limit update to the direct session
// that carried the profile, before any picture decoding can occur.
func (c *Client) beginProfileForSession(from, communityID string, sec *session.SecureConn) bool {
	if communityID == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.peerAdmittedLocked(from, communityID) || !c.directFrameAllowedLocked(from, communityID, sec) {
		return false
	}
	if c.profileAt == nil {
		c.profileAt = map[string]map[string]time.Time{}
	}
	byPeer := c.profileAt[communityID]
	if byPeer == nil {
		byPeer = map[string]time.Time{}
		c.profileAt[communityID] = byPeer
	}
	if time.Since(byPeer[from]) < profileGap {
		return false
	}
	byPeer[from] = time.Now()
	return true
}

// handleProfile stores a nickname and picture received from a connected peer.
// The peer id is the authenticated sender, not a field inside the payload.
// communityID is the session or relay scope; a frame cannot choose another one.
// Text is sanitized and truncated at reception, with hostile flags retained for
// the UI. A picture that is not a JPEG or a PNG is ignored and the previous
// picture stays. An empty picture clears it. The name still updates.
func (c *Client) handleProfile(from, communityID string, payload []byte) {
	c.handleProfileForSession(from, communityID, payload, nil)
}

// handleProfileForSession stores a profile only if the direct session carrying
// it is still current when the profile is published.
func (c *Client) handleProfileForSession(from, communityID string, payload []byte, sec *session.SecureConn) {
	if !validHexID(from) || communityID == "" || len(payload) > maxProfilePayload {
		return
	}
	c.mu.RLock()
	self := c.identity != nil && c.identity.ID == from
	admitted := c.peerAdmittedLocked(from, communityID) && c.directFrameAllowedLocked(from, communityID, sec)
	c.mu.RUnlock()
	if self || !admitted || !c.beginProfileForSession(from, communityID, sec) {
		return
	}
	// RawMessage distinguishes an omitted description (preserve the old value)
	// from null or a wrong JSON type (a non-conforming received value).
	var wire struct {
		Name        json.RawMessage `json:"name"`
		Avatar      string          `json:"avatar"`
		Description json.RawMessage `json:"description"`
	}
	if json.Unmarshal(payload, &wire) != nil {
		return
	}
	name := ""
	nameConforming := true
	if len(wire.Name) > 0 {
		var rawName string
		jsonOK := strings.TrimSpace(string(wire.Name)) != "null" && json.Unmarshal(wire.Name, &rawName) == nil
		if !jsonOK {
			nameConforming = false
		} else {
			name, nameConforming = protocol.SanitizeNickname(rawName)
		}
	}
	avatar := ""
	avatarOK := wire.Avatar == ""
	if wire.Avatar != "" {
		shrunk, err := shrinkAvatar(wire.Avatar)
		if err == nil {
			avatar = shrunk
			avatarOK = true
		}
	}
	description := ""
	descriptionSet := len(wire.Description) > 0
	descriptionConforming := true
	if descriptionSet {
		var rawDescription string
		jsonOK := strings.TrimSpace(string(wire.Description)) != "null" && json.Unmarshal(wire.Description, &rawDescription) == nil
		if !jsonOK {
			descriptionConforming = false
		} else {
			description, descriptionConforming = protocol.SanitizeProfileDescription(rawDescription)
		}
	}
	c.mu.Lock()
	// Admission may have changed while the picture was decoded. Recheck it in
	// the same critical section that stores the new profile.
	if !c.peerAdmittedLocked(from, communityID) || !c.directFrameAllowedLocked(from, communityID, sec) {
		c.mu.Unlock()
		return
	}
	changed := c.storeProfileLockedHostile(from, communityID, name, avatar, description, avatarOK, descriptionSet, !nameConforming, descriptionSet && !descriptionConforming)
	c.mu.Unlock()
	if changed {
		log.Printf("profile from %s [%s]", shortID(from), shortID(communityID))
		c.saveProfiles()
	}
}

// storeProfileLocked applies one accepted, already sanitized profile in one
// community. It is kept for callers that do not have reception flags.
// The caller holds c.mu and has rechecked admission.
func (c *Client) storeProfileLocked(from, communityID, name, avatar, description string, avatarOK, descriptionSet bool) bool {
	return c.storeProfileLockedHostile(from, communityID, name, avatar, description, avatarOK, descriptionSet, false, false)
}

// storeProfileLockedHostile applies one accepted profile and records which
// received text fields needed sanitization. The caller holds c.mu and has
// rechecked admission. avatarOK is false when the picture was refused.
// descriptionSet is false for older payloads that do not contain a description,
// so their existing description and its warning are preserved.
func (c *Client) storeProfileLockedHostile(from, communityID, name, avatar, description string, avatarOK, descriptionSet, nameHostile, descriptionHostile bool) bool {
	if c.profiles == nil {
		c.profiles = map[string]map[string]peerProfile{}
	}
	profiles := c.profiles[communityID]
	if profiles == nil {
		profiles = map[string]peerProfile{}
		c.profiles[communityID] = profiles
	}
	prev := profiles[from]
	next := prev
	next.Name = name
	next.NameHostile = nameHostile
	next.Seen = time.Now().Unix()
	if avatarOK {
		next.Avatar = avatar
	}
	if descriptionSet {
		next.Description = description
		next.DescriptionHostile = descriptionHostile
	}
	if next.Name == prev.Name && next.Avatar == prev.Avatar && next.Description == prev.Description &&
		next.NameHostile == prev.NameHostile && next.DescriptionHostile == prev.DescriptionHostile {
		profiles[from] = next
		return false
	}
	if next.Name == "" && next.Avatar == "" && next.Description == "" && !next.NameHostile && !next.PresenceNameHostile && !next.DescriptionHostile {
		delete(profiles, from)
		if len(profiles) == 0 {
			delete(c.profiles, communityID)
		}
	} else {
		profiles[from] = next
		c.evictProfilesLocked()
	}
	c.profileRev++
	return true
}

// announceProfile sends this client's name and picture to every linked peer.
// A direct session carries it in a frame. A relay peer gets one encrypted relay.
// The same payload is not sent twice.
func (c *Client) announceProfile() {
	type dest struct {
		id  string
		cid string
		sec *session.SecureConn
	}
	c.mu.RLock()
	var list []dest
	for id, sec := range c.conns {
		list = append(list, dest{id, c.linkCommunity[id], sec})
	}
	for communityID, peers := range c.relayMode {
		for id, on := range peers {
			if !on {
				continue
			}
			if c.conns[id] != nil && c.linkCommunity[id] == communityID {
				continue
			}
			list = append(list, dest{id, communityID, nil})
		}
	}
	server := c.config.ServerURL
	c.mu.RUnlock()
	for _, d := range list {
		c.shareProfileWith(d.id, d.cid, d.sec, server)
	}
}

// shareProfileWith sends the local profile to one peer.
// sec nil uses the relay and needs the community that reaches that peer.
// A refused send forgets the payload hash so a later call tries again.
func (c *Client) shareProfileWith(peerID, communityID string, sec *session.SecureConn, server string) {
	defer recoverP2P("profile")
	if !validHexID(peerID) || communityID == "" {
		return
	}
	// Take the payload while holding the announcement lock. storeAvatar marks
	// a pending avatar before changing the config, so a send cannot capture a
	// new avatar before its quiet period.
	c.profileAnnounceMu.Lock()
	if c.avatarAnnouncePending {
		c.profileAnnounceMu.Unlock()
		return
	}
	payload, sum, err := c.profilePayload()
	c.profileAnnounceMu.Unlock()
	if err != nil {
		return
	}
	// The hash reserves a send while network I/O is in flight. If the path is
	// refused or fails, release that reservation so a later attempt can retry.
	reserved, keep := false, false
	defer func() {
		if !reserved || keep {
			return
		}
		c.mu.Lock()
		if c.profileSent[communityID] != nil && c.profileSent[communityID][peerID] == sum {
			delete(c.profileSent[communityID], peerID)
			if len(c.profileSent[communityID]) == 0 {
				delete(c.profileSent, communityID)
			}
		}
		c.mu.Unlock()
	}()
	c.mu.Lock()
	if c.identity != nil && peerID == c.identity.ID {
		c.mu.Unlock()
		return
	}
	if c.profileSent == nil {
		c.profileSent = map[string]map[string]string{}
	}
	sent := c.profileSent[communityID]
	if sent == nil {
		sent = map[string]string{}
		c.profileSent[communityID] = sent
	}
	if sent[peerID] == sum {
		c.mu.Unlock()
		return
	}
	sent[peerID] = sum
	reserved = true
	// A profile is community data in both directions. Refuse a revoked sender,
	// and never turn a direct link into a relay send for another community.
	if !c.peerAdmittedLocked(peerID, communityID) {
		c.mu.Unlock()
		return
	}
	if sec != nil {
		if c.conns[peerID] != sec || c.linkCommunity[peerID] != communityID || c.relayModeFor(peerID, communityID) {
			c.mu.Unlock()
			return
		}
	} else if c.conns[peerID] != nil && c.linkCommunity[peerID] == communityID {
		// The direct path for this community is already available; do not
		// send a duplicate profile through its relay.
		c.mu.Unlock()
		return
	}
	secret := ""
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			secret = comm.Secret
			break
		}
	}
	id := c.identity
	c.mu.Unlock()
	// A newer avatar change may have started while the path was being checked.
	// Do not send a profile into the new debounce window.
	c.profileAnnounceMu.Lock()
	pending := c.avatarAnnouncePending
	c.profileAnnounceMu.Unlock()
	if pending {
		return
	}
	var sendErr error
	if sec != nil {
		sendErr = c.writeDirectMessage(peerID, communityID, sec, payload)
	} else if id != nil && server != "" && secret != "" && c.peerCurrentlyAdmitted(peerID, communityID) && c.serverWorkAllowed() {
		sendErr = client.RelayMessage(server, communityID, secret, peerID, string(payload), id)
	} else {
		sendErr = errors.New("no path")
	}
	if sendErr != nil {
		log.Printf("profile to %s [%s]: %v", shortID(peerID), shortID(communityID), sendErr)
	} else {
		keep = true
	}
}

// profilePayload is the PROFILE frame and the hash used to skip a repeat.
// A stored picture that is still too large is reduced once and saved.
func (c *Client) profilePayload() ([]byte, string, error) {
	c.mu.RLock()
	name, _ := protocol.SanitizeNickname(c.config.Nickname)
	avatar := c.config.Avatar
	description, _ := protocol.SanitizeProfileDescription(c.config.Description)
	c.mu.RUnlock()
	if avatar != "" && !avatarFits(avatar) {
		shrunk, err := shrinkAvatar(avatar)
		if err != nil {
			shrunk = ""
		}
		c.mu.Lock()
		c.config.Avatar = shrunk
		if err := c.writeConfig(); err != nil {
			log.Printf("save avatar: %v", err)
		}
		c.mu.Unlock()
		avatar = shrunk
	}
	body, err := json.Marshal(struct {
		Name        string  `json:"name,omitempty"`
		Avatar      string  `json:"avatar,omitempty"`
		Description *string `json:"description,omitempty"`
	}{Name: name, Avatar: avatar, Description: &description})
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(body)
	frame := append([]byte("PROFILE "), body...)
	return frame, hex.EncodeToString(sum[:]), nil
}

// profilesForUI is the community-partitioned book the page paints, without
// the eviction clock. The caller holds c.mu. Keeping the community as the first
// key prevents a peer's profile in one community from being reused in another.
func (c *Client) profilesForUI() map[string]map[string]map[string]any {
	out := map[string]map[string]map[string]any{}
	for communityID, profiles := range c.profiles {
		for id, p := range profiles {
			if c.identity != nil && id == c.identity.ID {
				continue
			}
			avatar := ""
			if avatarFits(p.Avatar) {
				avatar = p.Avatar
			}
			if p.Name == "" && avatar == "" && p.Description == "" && !p.NameHostile && !p.PresenceNameHostile && !p.DescriptionHostile {
				continue
			}
			item := map[string]any{}
			if p.Name != "" {
				item["name"] = p.Name
			}
			if avatar != "" {
				item["avatar"] = avatar
			}
			if p.Description != "" {
				item["description"] = p.Description
			}
			if p.NameHostile || p.PresenceNameHostile || p.DescriptionHostile {
				item["hostile"] = true
			}
			if out[communityID] == nil {
				out[communityID] = map[string]map[string]any{}
			}
			out[communityID][id] = item
		}
	}
	return out
}

// wallWireMessage is the encrypted wall line for one post.
// Name is the sanitized nickname at posting time. Readers show it when the
// author is away; NameHostile preserves a non-conforming legacy value.
func wallWireMessage(from, text, name string, ts int64) ChatMsg {
	clean, conforming := protocol.SanitizeNickname(name)
	return ChatMsg{From: from, Text: text, TS: ts, Name: clean, NameHostile: !conforming}
}

// avatarFits reports whether s is a small JPEG or PNG data URL safe to store and paint.
func avatarFits(s string) bool {
	if s == "" || len(s) > avatarDataMax || strings.ContainsAny(s, "\"'<> \t\r\n") {
		return false
	}
	if !strings.HasPrefix(s, "data:image/jpeg;base64,") && !strings.HasPrefix(s, "data:image/png;base64,") {
		return false
	}
	raw := s[strings.IndexByte(s, ',')+1:]
	if raw == "" {
		return false
	}
	for _, c := range raw {
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '+', c == '/', c == '=':
		default:
			return false
		}
	}
	return true
}

// shrinkAvatar rebuilds a data URL as a small JPEG or PNG.
// Anything that is not a real picture returns an error and must not be stored.
func shrinkAvatar(dataURL string) (string, error) {
	raw, err := decodeDataImage(dataURL)
	if err != nil {
		return "", err
	}
	format, pixels, err := imageutil.ReencodeAvatar(raw)
	if err != nil {
		return "", err
	}
	return avatarDataURL(format, pixels), nil
}

// decodeDataImage returns the bytes of a data URL image.
// The MIME type is not trusted: the decoder checks the bytes.
func decodeDataImage(dataURL string) ([]byte, error) {
	if !strings.HasPrefix(dataURL, "data:image/") {
		return nil, errors.New("image refusée")
	}
	comma := strings.IndexByte(dataURL, ',')
	if comma < 0 || comma > 128 || len(dataURL) > 12<<20 {
		return nil, errors.New("image refusée")
	}
	raw, err := base64.StdEncoding.DecodeString(dataURL[comma+1:])
	if err != nil || len(raw) == 0 || len(raw) > imageutil.MaxInput {
		return nil, errors.New("image illisible")
	}
	return raw, nil
}

// avatarDataURL is the data URL of a reduced profile picture.
func avatarDataURL(format string, pixels []byte) string {
	mime := "image/jpeg"
	if format == "png" {
		mime = "image/png"
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(pixels)
}
