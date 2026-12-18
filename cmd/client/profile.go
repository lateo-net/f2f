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

// peerProfile is the display name and picture last received for one member.
// Seen orders eviction. The picture is a small JPEG or PNG data URL.
type peerProfile struct {
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
	Seen   int64  `json:"seen,omitempty"`
}

// profileGap is the shortest pause between two profile updates from one peer.
// The picture is decoded, so a faster repeat would spend CPU on a flood.
const profileGap = 30 * time.Second

// profileBookCap is how many members this client remembers after they leave.
// Online members are kept in preference when the book is over the cap.
const profileBookCap = 128

// maxProfilePayload is the largest PROFILE body accepted before decoding.
// A real profile picture is at most imageutil.AvatarBytes once reduced.
const maxProfilePayload = 64 << 10

// avatarDataMax is the largest data URL stored for a profile picture.
const avatarDataMax = 48 << 10

// loadProfiles restores names and pictures from the last run.
// A missing file means this client has not received a profile yet.
// A picture that is not a small JPEG or PNG is dropped.
func (c *Client) loadProfiles() {
	b, err := os.ReadFile(statePath("f2f-profiles.json"))
	if err != nil {
		return
	}
	var raw map[string]peerProfile
	if json.Unmarshal(b, &raw) != nil || raw == nil {
		return
	}
	clean := make(map[string]peerProfile, len(raw))
	for id, p := range raw {
		if !validHexID(id) {
			continue
		}
		name, ok := protocol.CleanNickname(p.Name)
		if !ok {
			name = ""
		}
		if !avatarFits(p.Avatar) {
			p.Avatar = ""
		}
		if name == "" && p.Avatar == "" {
			continue
		}
		p.Name = name
		clean[id] = p
	}
	c.mu.Lock()
	c.profiles = clean
	c.mu.Unlock()
}

// saveProfiles writes the profile book.
// The file holds display names and pictures, not secrets. The mode is 0600.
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

// notePresenceProfile remembers a signed nickname and the community used to reach this peer.
// The caller holds c.mu. An empty name clears the stored one and leaves the picture.
// The return value is true when the book changed and should be saved.
func (c *Client) notePresenceProfile(peerID, communityID, name string) bool {
	if !validHexID(peerID) || c.identity == nil || peerID == c.identity.ID {
		return false
	}
	if c.linkCommunity == nil {
		c.linkCommunity = map[string]string{}
	}
	if communityID != "" {
		c.linkCommunity[peerID] = communityID
	}
	clean, ok := protocol.CleanNickname(name)
	if !ok {
		return false
	}
	if c.profiles == nil {
		c.profiles = map[string]peerProfile{}
	}
	prev := c.profiles[peerID]
	prev.Seen = time.Now().Unix()
	if prev.Name == clean && (clean != "" || prev.Avatar != "") {
		c.profiles[peerID] = prev
		return false
	}
	if clean == "" && prev.Avatar == "" {
		delete(c.profiles, peerID)
		return prev.Name != ""
	}
	prev.Name = clean
	c.profiles[peerID] = prev
	c.profileRev++
	c.evictProfilesLocked()
	return true
}

// evictProfilesLocked drops the oldest offline profiles past profileBookCap.
// The caller holds c.mu. Online members are removed only when every entry is online.
func (c *Client) evictProfilesLocked() {
	online := map[string]bool{}
	for _, list := range c.peers {
		for _, p := range list {
			online[p.PeerID] = true
		}
	}
	for len(c.profiles) > profileBookCap {
		drop := ""
		oldest := int64(1<<63 - 1)
		fallback := ""
		fallbackSeen := oldest
		for id, p := range c.profiles {
			if p.Seen < fallbackSeen {
				fallbackSeen = p.Seen
				fallback = id
			}
			if online[id] {
				continue
			}
			if p.Seen < oldest {
				oldest = p.Seen
				drop = id
			}
		}
		if drop == "" {
			drop = fallback
		}
		if drop == "" {
			return
		}
		delete(c.profiles, drop)
	}
}

// beginProfile reports whether this peer may update a profile now.
// The clock moves even when the picture is later refused, so a flood of
// bad images is decoded at most once per profileGap.
func (c *Client) beginProfile(from string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.profileAt == nil {
		c.profileAt = map[string]time.Time{}
	}
	if time.Since(c.profileAt[from]) < profileGap {
		return false
	}
	c.profileAt[from] = time.Now()
	return true
}

// handleProfile stores a nickname and picture received from a connected peer.
// The peer id is the authenticated sender, not a field inside the payload.
// A picture that is not a JPEG or a PNG is ignored and the previous picture stays.
// An empty picture clears it. The name still updates.
func (c *Client) handleProfile(from string, payload []byte) {
	if !validHexID(from) || len(payload) > maxProfilePayload {
		return
	}
	c.mu.RLock()
	self := c.identity != nil && c.identity.ID == from
	c.mu.RUnlock()
	if self || !c.beginProfile(from) {
		return
	}
	var wire struct {
		Name   string `json:"name"`
		Avatar string `json:"avatar"`
	}
	if json.Unmarshal(payload, &wire) != nil {
		return
	}
	name, ok := protocol.CleanNickname(wire.Name)
	if !ok {
		return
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
	c.mu.Lock()
	changed := c.storeProfileLocked(from, name, avatar, avatarOK)
	c.mu.Unlock()
	if changed {
		log.Printf("profile from %s", shortID(from))
		c.saveProfiles()
	}
}

// storeProfileLocked applies one accepted profile.
// The caller holds c.mu. avatarOK is false when the picture was refused.
func (c *Client) storeProfileLocked(from, name, avatar string, avatarOK bool) bool {
	if c.profiles == nil {
		c.profiles = map[string]peerProfile{}
	}
	prev := c.profiles[from]
	next := prev
	next.Name = name
	next.Seen = time.Now().Unix()
	if avatarOK {
		next.Avatar = avatar
	}
	if next.Name == prev.Name && next.Avatar == prev.Avatar {
		c.profiles[from] = next
		return false
	}
	if next.Name == "" && next.Avatar == "" {
		delete(c.profiles, from)
	} else {
		c.profiles[from] = next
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
	for id, on := range c.relayMode {
		if !on {
			continue
		}
		if _, direct := c.conns[id]; direct {
			continue
		}
		list = append(list, dest{id, c.linkCommunity[id], nil})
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
	if !validHexID(peerID) {
		return
	}
	payload, sum, err := c.profilePayload()
	if err != nil {
		return
	}
	c.mu.Lock()
	if c.identity != nil && peerID == c.identity.ID {
		c.mu.Unlock()
		return
	}
	if c.profileSent == nil {
		c.profileSent = map[string]string{}
	}
	if c.profileSent[peerID] == sum {
		c.mu.Unlock()
		return
	}
	c.profileSent[peerID] = sum
	if communityID != "" {
		if c.linkCommunity == nil {
			c.linkCommunity = map[string]string{}
		}
		c.linkCommunity[peerID] = communityID
	} else {
		communityID = c.linkCommunity[peerID]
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
	var sendErr error
	if sec != nil {
		sendErr = sec.WriteMessage(payload)
	} else if id != nil && server != "" && secret != "" && communityID != "" {
		sendErr = client.RelayMessage(server, communityID, secret, peerID, string(payload), id)
	} else {
		sendErr = errors.New("no path")
	}
	if sendErr != nil {
		c.mu.Lock()
		if c.profileSent[peerID] == sum {
			delete(c.profileSent, peerID)
		}
		c.mu.Unlock()
		log.Printf("profile to %s: %v", shortID(peerID), sendErr)
	}
}

// profilePayload is the PROFILE frame and the hash used to skip a repeat.
// A stored picture that is still too large is reduced once and saved.
func (c *Client) profilePayload() ([]byte, string, error) {
	c.mu.RLock()
	name, _ := protocol.CleanNickname(c.config.Nickname)
	avatar := c.config.Avatar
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
		Name   string `json:"name,omitempty"`
		Avatar string `json:"avatar,omitempty"`
	}{Name: name, Avatar: avatar})
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(body)
	frame := append([]byte("PROFILE "), body...)
	return frame, hex.EncodeToString(sum[:]), nil
}

// profilesForUI is the book the page paints, without the eviction clock.
// The caller holds c.mu.
func (c *Client) profilesForUI() map[string]map[string]string {
	out := map[string]map[string]string{}
	for id, p := range c.profiles {
		if c.identity != nil && id == c.identity.ID {
			continue
		}
		avatar := ""
		if avatarFits(p.Avatar) {
			avatar = p.Avatar
		}
		if p.Name == "" && avatar == "" {
			continue
		}
		item := map[string]string{}
		if p.Name != "" {
			item["name"] = p.Name
		}
		if avatar != "" {
			item["avatar"] = avatar
		}
		out[id] = item
	}
	return out
}

// wallWireMessage is the encrypted wall line for one post.
// Name is the nickname at posting time. Readers show it when the author is away.
func wallWireMessage(from, text, name string, ts int64) ChatMsg {
	clean, ok := protocol.CleanNickname(name)
	if !ok {
		clean = ""
	}
	return ChatMsg{From: from, Text: text, TS: ts, Name: clean}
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
