package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"f2f/internal/avatars"
)

// avatarCacheControl keeps avatar responses cached for one day. In debug mode,
// responses must be revalidated: no-store would leave an older cached response
// in place instead of replacing it with the freshly fetched portrait.
func avatarCacheControl() string {
	if debugLogging {
		return "no-cache"
	}
	return "private, max-age=86400"
}

// handleAvatarCatalog lists the portrait sheets compiled into this client.
// The pictures themselves are fetched one face at a time, so /state stays small.
func (c *Client) handleAvatarCatalog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	sheets, err := avatars.Catalog()
	if err != nil {
		http.Error(w, "avatars indisponibles", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", avatarCacheControl())
	if r.Method == http.MethodHead {
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"sheets": sheets})
}

// handleAvatarFace serves one reduced portrait from an embedded sheet.
// The sheet id and the face index are checked against the catalog.
func (c *Client) handleAvatarFace(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("sheet"))
	n, err := strconv.Atoi(r.URL.Query().Get("n"))
	if err != nil {
		http.Error(w, "avatar inconnu", http.StatusBadRequest)
		return
	}
	face, err := avatars.LookupFace(id, n)
	if err != nil {
		http.Error(w, "avatar inconnu", http.StatusNotFound)
		return
	}
	mime := "image/jpeg"
	if face.Format == "png" {
		mime = "image/png"
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", avatarCacheControl())
	w.Header().Set("Content-Length", strconv.Itoa(len(face.Pixels)))
	if r.Method == http.MethodHead {
		return
	}
	w.Write(face.Pixels)
}

// pickAvatar stores one embedded portrait as this client's avatar.
// The face is already reduced; it is encoded again as a profile data URL.
func (c *Client) pickAvatar(pick string) error {
	id, n, ok := splitAvatarPick(pick)
	if !ok {
		return errAvatarPick
	}
	face, err := avatars.LookupFace(id, n)
	if err != nil {
		return errAvatarPick
	}
	next := avatarDataURL(face.Format, face.Pixels)
	if !avatarFits(next) {
		return errAvatarPick
	}
	return c.storeAvatar(next, id+"/"+strconv.Itoa(n))
}

// safeAvatarPick keeps a stored pick that can be shown in the settings page.
// Anything else is dropped so an edited config cannot inject markup.
func safeAvatarPick(pick string) string {
	id, n, ok := splitAvatarPick(pick)
	if !ok {
		return ""
	}
	return id + "/" + strconv.Itoa(n)
}

// splitAvatarPick reads a sheet id and a face index from "sheet/n".
func splitAvatarPick(pick string) (string, int, bool) {
	id, raw, ok := strings.Cut(pick, "/")
	if !ok || id == "" || raw == "" || strings.Contains(raw, "/") {
		return "", 0, false
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n >= avatars.FacesPerSheet {
		return "", 0, false
	}
	return id, n, true
}

// storeAvatar saves a reduced profile picture and schedules its propagation.
// A changed avatar is announced only after profileGap without another change.
// pick is the embedded face id, or empty after a personal upload.
func (c *Client) storeAvatar(next, pick string) error {
	c.profileAnnounceMu.Lock()
	defer c.profileAnnounceMu.Unlock()

	c.mu.Lock()
	previousAvatar, previousPick := c.config.Avatar, c.config.AvatarPick
	avatarChanged := previousAvatar != next
	c.config.Avatar = next
	c.config.AvatarPick = pick
	c.mu.Unlock()

	previousPending := c.avatarAnnouncePending
	previousGeneration := c.avatarAnnounceGeneration
	if avatarChanged {
		// Mark the debounce before saving or announcing. Other profile sends
		// now wait, and a failed save can restore the previous state.
		c.avatarAnnouncePending = true
		c.avatarAnnounceGeneration++
	}

	if err := c.saveConfig(); err != nil {
		c.mu.Lock()
		c.config.Avatar, c.config.AvatarPick = previousAvatar, previousPick
		c.mu.Unlock()
		if avatarChanged {
			c.avatarAnnouncePending = previousPending
			c.avatarAnnounceGeneration = previousGeneration
		}
		return err
	}
	if avatarChanged {
		c.armAvatarAnnouncementLocked(profileGap, c.avatarAnnounceGeneration, c.announceProfile)
	}
	return nil
}

// armAvatarAnnouncementLocked schedules one latest-profile announcement after
// delay. The caller holds profileAnnounceMu. Stopping the previous timer and
// checking the generation prevent an older change from being published.
func (c *Client) armAvatarAnnouncementLocked(delay time.Duration, generation uint64, announce func()) {
	if c.avatarAnnounceTimer != nil {
		c.avatarAnnounceTimer.Stop()
	}
	c.avatarAnnounceTimer = time.AfterFunc(delay, func() {
		c.finishAvatarAnnouncement(generation, announce)
	})
}

// finishAvatarAnnouncement clears the debounce and announces only if this is
// still the latest avatar generation. A stale or duplicate timer does nothing.
func (c *Client) finishAvatarAnnouncement(generation uint64, announce func()) {
	c.profileAnnounceMu.Lock()
	if generation != c.avatarAnnounceGeneration || !c.avatarAnnouncePending {
		c.profileAnnounceMu.Unlock()
		return
	}
	c.avatarAnnouncePending = false
	c.avatarAnnounceTimer = nil
	c.profileAnnounceMu.Unlock()
	announce()
}

// errAvatarPick is returned when a settings pick is not one of the embedded faces.
var errAvatarPick = errors.New("avatar refusé")
