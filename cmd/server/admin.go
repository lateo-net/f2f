//go:build linux

package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/storage"
)

// adminInfo is the loopback-only control endpoint description written next to
// the server database. The token is a secret and is never logged.
type adminInfo struct {
	Address string `json:"address"`
	Token   string `json:"token"`
}

// adminRequest is one local administration command.
type adminRequest struct {
	Command string `json:"command"`
	ID      string `json:"id,omitempty"`
	Yes     bool   `json:"yes,omitempty"`
	Force   bool   `json:"force,omitempty"`
}

// adminPeerRow describes one active community and its current member count.
type adminPeerRow struct {
	ID      string `json:"id"`
	Members int    `json:"members"`
}

// adminInfoPath returns the control-file path associated with one server
// configuration (or with the database when no config file is supplied).
func adminInfoPath(controlPath string) string { return controlPath + ".admin" }

// reloadMarkerPath returns the marker that records a graceful reload in progress.
func reloadMarkerPath(controlPath string) string { return controlPath + ".reload" }

// createReloadMarker atomically marks a reload in progress. An existing marker
// means another reload is already running and must not be started twice.
func createReloadMarker(controlPath string) error {
	path := reloadMarkerPath(controlPath)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return errors.New("reload already in progress")
		}
		return err
	}
	defer file.Close()
	_, err = file.WriteString("reload\n")
	return err
}

// adminHandler serves local administration commands. The token and loopback
// listener keep these operations off the public API.
type adminHandler struct {
	server   *Server
	token    string
	shutdown func()
}

// ServeHTTP authenticates and dispatches one administration command.
func (h *adminHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-F2F-Admin-Token")), []byte(h.token)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req adminRequest
	if err := decodeCappedJSON(r, 64<<10, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	switch req.Command {
	case "ls":
		h.list(w)
	case "ps":
		h.peers(w)
	case "rm":
		h.remove(w, req)
	case "stop", "reload":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "accepted"})
		if h.shutdown != nil {
			go h.shutdown()
		}
	default:
		http.Error(w, "unknown admin command", http.StatusBadRequest)
	}
}

// list returns persisted community metadata without secrets.
func (h *adminHandler) list(w http.ResponseWriter) {
	if h.server.store == nil {
		http.Error(w, "database unavailable", http.StatusInternalServerError)
		return
	}
	rows, err := h.server.store.ListCommunities()
	if err != nil {
		http.Error(w, "database error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"communities": rows})
}

// peers returns active communities and their current member counts.
func (h *adminHandler) peers(w http.ResponseWriter) {
	h.server.mu.RLock()
	defer h.server.mu.RUnlock()
	out := make([]adminPeerRow, 0, len(h.server.communities))
	for cid, c := range h.server.communities {
		c.mu.RLock()
		count := activePeerCountLocked(c, time.Now().Unix())
		c.mu.RUnlock()
		out = append(out, adminPeerRow{ID: cid, Members: count})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"communities": out})
}

// remove deletes one community after confirmation. Active communities require
// both --yes and --force; the server publishes offline events before removal.
func (h *adminHandler) remove(w http.ResponseWriter, req adminRequest) {
	if !req.Yes {
		http.Error(w, "confirmation required: use --yes", http.StatusBadRequest)
		return
	}
	if !protocol.ValidCommunityID(req.ID) {
		http.Error(w, "invalid community id", http.StatusBadRequest)
		return
	}
	if h.server.store == nil {
		http.Error(w, "database unavailable", http.StatusInternalServerError)
		return
	}
	if _, _, err := h.server.store.GetCommunity(req.ID); err != nil {
		if errors.Is(err, storage.ErrCommunityNotFound) {
			http.Error(w, "community not found", http.StatusNotFound)
		} else {
			http.Error(w, "database error", http.StatusInternalServerError)
		}
		return
	}

	h.server.mu.Lock()
	defer h.server.mu.Unlock()
	if c := h.server.communities[req.ID]; c != nil {
		c.mu.Lock()
		active := activePeerCountLocked(c, time.Now().Unix())
		if active > 0 && !req.Force {
			c.mu.Unlock()
			http.Error(w, "active members require --force", http.StatusConflict)
			return
		}
		for peerID := range c.peers {
			h.server.publishPeerLocked(c, peerEvent{PeerID: peerID, Online: false})
		}
		c.mu.Unlock()
	}
	if err := h.server.store.DeleteCommunity(req.ID); err != nil {
		if errors.Is(err, storage.ErrCommunityNotFound) {
			http.Error(w, "community not found", http.StatusNotFound)
		} else {
			http.Error(w, "database error", http.StatusInternalServerError)
		}
		return
	}
	delete(h.server.communities, req.ID)
	clearAdminCommunityState(h.server, req.ID)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "deleted", "id": req.ID})
}

// clearAdminCommunityState removes in-memory state owned by one community.
// The caller holds s.mu for writing.
func clearAdminCommunityState(s *Server, cid string) {
	delete(s.communities, cid)
	prefix := cid + "\x00"
	for key := range s.botMemory {
		if strings.HasPrefix(key, prefix) {
			delete(s.botMemory, key)
		}
	}
	for key := range s.botEpoch {
		if strings.HasPrefix(key, prefix) {
			delete(s.botEpoch, key)
		}
	}
	for key := range s.botNotice {
		if strings.HasPrefix(key, prefix) {
			delete(s.botNotice, key)
		}
	}
	for key := range s.indexAsk {
		if strings.Contains(key, cid) {
			delete(s.indexAsk, key)
		}
	}
	for key := range s.lockouts {
		if strings.HasSuffix(key, "|"+cid) {
			delete(s.lockouts, key)
		}
	}
	delete(s.wallFetches, cid)
}

// startAdminServer starts a loopback-only administration endpoint and writes
// its address and token to a mode-0600 control file for this configuration.
func startAdminServer(s *Server, controlPath string, shutdown func()) (net.Listener, string, func(), error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, "", nil, err
	}
	token := hex.EncodeToString(raw[:])
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, "", nil, err
	}
	info := adminInfo{Address: ln.Addr().String(), Token: token}
	data, err := json.Marshal(info)
	if err != nil {
		ln.Close()
		return nil, "", nil, err
	}
	path := adminInfoPath(controlPath)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		ln.Close()
		return nil, "", nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("/admin", &adminHandler{server: s, token: token, shutdown: shutdown})
	adminHTTP := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       32 * time.Second,
		WriteTimeout:      32 * time.Second,
		IdleTimeout:       64 * time.Second,
	}
	go func() { _ = adminHTTP.Serve(ln) }()
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = adminHTTP.Shutdown(ctx)
			_ = ln.Close()
		})
	}
	return ln, path, cleanup, nil
}

// closeServerStores closes the durable stores owned by one server instance.
// It is called during admin shutdown and reload, before the control file is
// removed so a replacement server cannot open the database too early.
func closeServerStores(s *Server) {
	if s.store != nil {
		_ = s.store.Close()
	}
	if s.metrics != nil {
		_ = s.metrics.Close()
	}
}
