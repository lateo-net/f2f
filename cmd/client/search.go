package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"f2f/internal/files"
)

// peerResultCount counts files offered live by other members.
// A file indexed on this computer, and a name only copied from a server index,
// are shown beside that list and are not part of this count.
func peerResultCount(hits []SearchHit) int {
	n := 0
	for _, h := range hits {
		if h.Local || h.Seen {
			continue
		}
		n++
	}
	return n
}

// trimSearchResults keeps every local hit, every recently seen name, and the newest live offers.
// Those two lists sit outside the peer budget, so a long offer list cannot push them off.
func trimSearchResults(hits []SearchHit) []SearchHit {
	if peerResultCount(hits) <= maxKeptPeerHits {
		return hits
	}
	kept := make([]SearchHit, 0, len(hits))
	peer := make([]SearchHit, 0, len(hits))
	for _, h := range hits {
		if h.Local || h.Seen {
			kept = append(kept, h)
			continue
		}
		peer = append(peer, h)
	}
	if len(peer) > maxKeptPeerHits {
		peer = peer[len(peer)-maxKeptPeerHits:]
	}
	return append(kept, peer...)
}

// handleSearchResp records files offered by one peer.
// communityID is the session that carried the answer. A file stamped for
// another community is dropped: an older peer may still offer its whole index.
func (c *Client) handleSearchResp(from, communityID string, payload []byte) {
	var resp files.SearchResp
	if err := json.Unmarshal(payload, &resp); err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.searchQuery == "" || time.Now().After(c.searchUntil) {
		return
	}
	key := "latest"
	kept := 0
	for _, f := range resp.Files {
		if kept >= maxSearchHits {
			break
		}
		if !c.shareVisibleOn(f.Community, communityID) {
			continue
		}
		if !peerHitOK(f, c.searchQuery, c.searchKind) {
			continue
		}
		c.searchResults[key] = append(c.searchResults[key], SearchHit{
			Name:   f.Name,
			Size:   f.Size,
			Hash:   f.Hash,
			PeerID: from,
		})
		kept++
	}
	c.searchResults[key] = trimSearchResults(c.searchResults[key])
	if kept > 0 {
		c.searchStatus = "ok"
	}
	log.Printf("search results from %s: %d kept", from[:min(8, len(from))], kept)
}

// revealLocation opens the folder that contains a shared file.
// The path must already be in this client's index; any other path is refused.
func (c *Client) revealLocation(path string) error {
	clean := filepath.Clean(strings.TrimSpace(path))
	if clean == "" || clean == "." {
		return fmt.Errorf("chemin refusé")
	}
	if abs, err := filepath.Abs(clean); err == nil {
		clean = abs
	}
	c.mu.RLock()
	var match string
	for _, m := range c.fileIdx {
		if m.Path == "" {
			continue
		}
		indexed := filepath.Clean(m.Path)
		if abs, err := filepath.Abs(indexed); err == nil {
			indexed = abs
		}
		if indexed == clean {
			match = clean
			break
		}
	}
	c.mu.RUnlock()
	if match == "" {
		return fmt.Errorf("ce fichier n'est pas dans un dossier partagé")
	}
	if _, err := os.Stat(match); err != nil {
		return fmt.Errorf("fichier introuvable")
	}
	return openInFileManager(match)
}

// openInFileManager shows the folder of file without opening the file itself.
func openInFileManager(file string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", "/select,"+file)
	case "darwin":
		cmd = exec.Command("open", "-R", file)
	default:
		cmd = exec.Command("xdg-open", filepath.Dir(file))
	}
	return cmd.Start()
}

// revealDownloadedFolder opens the configured folder for a completed local download.
func (c *Client) revealDownloadedFolder(name string) error {
	name = strings.TrimSpace(name)
	if name == "" || filepath.Base(name) != name {
		return fmt.Errorf("nom de fichier refusé")
	}
	c.mu.RLock()
	completed := false
	for _, download := range c.downloads {
		if download.Name == name && download.Status == "done" {
			completed = true
			break
		}
	}
	dir := c.config.DownloadDir
	c.mu.RUnlock()
	if !completed {
		return fmt.Errorf("ce téléchargement n'est pas terminé")
	}
	if strings.TrimSpace(dir) == "" {
		dir = defaultDownloadDir()
	}
	file := filepath.Join(dir, name)
	if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("fichier téléchargé introuvable")
	}
	return openDownloadFolder(dir)
}

// openDownloadFolder asks the platform's file manager to show a directory.
func openDownloadFolder(dir string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", dir)
	case "darwin":
		cmd = exec.Command("open", dir)
	default:
		cmd = exec.Command("xdg-open", dir)
	}
	return cmd.Start()
}

// startDownload queues one incoming file.
// A free slot and a direct connection start it; otherwise it waits.
// The bool is false when the name is refused or the waiting list is full.
func (c *Client) startDownload(peerID, name string, total int64) bool {
	if !validHexID(peerID) || !acceptTransferName(name) || total < 0 {
		return false
	}
	return c.enqueueDownload(peerID, name, total, -1, 0)
}

// scoreOf returns the recent transfer speed of one peer.
func (c *Client) scoreOf(peerID string) int64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if s, ok := c.peerScores[peerID]; ok {
		return s
	}
	return 0 // unknown = neutral
}

// sortPeersByScore orders peers by recent transfer speed.
func (c *Client) sortPeersByScore(peers []string) []string {
	type ps struct {
		id    string
		score int64
	}
	var list []ps
	for _, id := range peers {
		list = append(list, ps{id, c.scoreOf(id)})
	}
	// simple bubble for small lists
	for i := 0; i < len(list); i++ {
		for j := i + 1; j < len(list); j++ {
			if list[j].score > list[i].score {
				list[i], list[j] = list[j], list[i]
			}
		}
	}
	out := make([]string, len(list))
	for i, p := range list {
		out[i] = p.id
	}
	return out
}

// startMultiDownload queues one range per peer.
// Each range uses one download slot. Peers past the limit wait.
// The bool is false when nothing was queued or the waiting list refused a range.
func (c *Client) startMultiDownload(name string, total int64, peers []string) bool {
	if !acceptTransferName(name) || total < 0 || len(peers) == 0 {
		return false
	}
	peers = c.sortPeersByScore(peers)
	chunk := total / int64(len(peers))
	if chunk < 1 {
		chunk = total
	}
	accepted := false
	refused := false
	for i, peerID := range peers {
		if !validHexID(peerID) {
			refused = true
			continue
		}
		start := int64(i) * chunk
		length := chunk
		if i == len(peers)-1 {
			length = total - start
		}
		if length <= 0 {
			continue
		}
		if c.enqueueDownload(peerID, name, total, start, start+length) {
			accepted = true
			log.Printf("multi-source queued: %s [%d-%d] from %s", name, start, start+length, shortID(peerID))
		} else {
			refused = true
		}
	}
	return accepted && !refused
}

// acceptSearchQuery keeps a short trimmed query.
// Fewer than two runes, more than 64, or a control character is refused.
func acceptSearchQuery(q string) (string, bool) {
	q = strings.TrimSpace(q)
	n := utf8.RuneCountInString(q)
	if n < searchQueryMin || n > searchQueryMax {
		return "", false
	}
	for _, r := range q {
		if r < 32 || r == 127 {
			return "", false
		}
	}
	return q, true
}

// acceptSearchKind keeps a known file-type filter.
// An empty value means every type. Anything else is refused.
func acceptSearchKind(k string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case "", "all":
		return "", true
	case "image", "audio", "video", "doc", "archive":
		return strings.ToLower(strings.TrimSpace(k)), true
	default:
		return "", false
	}
}

// fileKind maps a file name to a search filter, or "other" when it has no known extension.
func fileKind(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".tif", ".tiff":
		return "image"
	case ".mp3", ".flac", ".ogg", ".wav", ".m4a", ".aac", ".opus":
		return "audio"
	case ".mp4", ".mkv", ".avi", ".webm", ".mov", ".divx":
		return "video"
	case ".pdf", ".doc", ".docx", ".odt", ".xls", ".xlsx", ".ods", ".ppt", ".pptx", ".odp", ".txt", ".md", ".rtf", ".rst", ".epub":
		return "doc"
	case ".zip", ".tar", ".gz", ".tgz", ".7z", ".rar", ".iso", ".img":
		return "archive"
	default:
		return "other"
	}
}

// peerHitOK reports whether a result offered by another member is safe to show.
// The name must match the query the user just sent, the chosen type, and stay a modest path.
// File size is not a filter: a shared ISO or other large file stays visible.
func peerHitOK(f files.FileMeta, query, kind string) bool {
	if f.Name == "" || len(f.Name) > 512 || strings.ContainsRune(f.Name, '\n') {
		return false
	}
	// An older client may still offer a name this filter now refuses.
	if files.SensitiveMeta(f.Name, f) {
		return false
	}
	if f.Size < 0 {
		return false
	}
	if kind != "" && fileKind(f.Name) != kind {
		return false
	}
	return containsFold(f.Name, query)
}

// allowPeerSearch lets one member ask at most once every four seconds.
func (c *Client) allowPeerSearch(from string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.searchSeen == nil {
		c.searchSeen = make(map[string]time.Time)
	}
	if t, ok := c.searchSeen[from]; ok && time.Since(t) < searchInterval {
		return false
	}
	c.searchSeen[from] = time.Now()
	return true
}

// searchLocal returns files matching the query and, when set, the type filter.
// Uses the trigram index only when the library exceeds the threshold.
// A blank query matches nothing: answering it would publish the whole library.
func (c *Client) searchLocal(query, kind string) []files.FileMeta {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if strings.TrimSpace(query) == "" {
		return nil
	}
	// Use inverted index only for large libraries.
	if len(c.fileIdx) < trigramThreshold {
		var matches []files.FileMeta
		for name, meta := range c.fileIdx {
			if files.SensitiveMeta(name, meta) {
				continue
			}
			if containsFold(name, query) && (kind == "" || fileKind(name) == kind) {
				matches = append(matches, meta)
			}
		}
		return matches
	}
	// trigram intersection for large libraries
	tris := trigrams(query)
	if len(tris) == 0 {
		return nil
	}
	counts := make(map[string]int)
	for _, tri := range tris {
		for _, name := range c.trigramIdx[tri] {
			counts[name]++
		}
	}
	var matches []files.FileMeta
	need := len(tris)
	for name, n := range counts {
		if n >= need && containsFold(name, query) && (kind == "" || fileKind(name) == kind) {
			if m, ok := c.fileIdx[name]; ok && !files.SensitiveMeta(name, m) {
				matches = append(matches, m)
			}
		}
	}
	return matches
}

// handleSearch answers one peer search with the files visible in communityID.
// The session does not name a second community, and a folder limited to
// another community must not appear in this answer.
func (c *Client) handleSearch(from, communityID string, payload []byte) {
	var req files.SearchReq
	if err := json.Unmarshal(payload, &req); err != nil {
		return
	}
	if !c.allowPeerSearch(from) {
		return
	}
	q, ok := acceptSearchQuery(req.Query)
	if !ok {
		log.Printf("search from %s rejected", from[:min(8, len(from))])
		return
	}
	kind, kok := acceptSearchKind(req.Kind)
	if !kok {
		log.Printf("search from %s rejected: type", from[:min(8, len(from))])
		return
	}
	matches := c.filesOfferedOn(communityID, q, kind)
	if len(matches) > maxSearchHits {
		matches = matches[:maxSearchHits]
	}
	resp := files.SearchResp{Files: matches}
	b, err := files.Encode("SEARCH_RESP", resp)
	if err != nil {
		return
	}
	c.mu.RLock()
	sec, live := c.conns[from]
	c.mu.RUnlock()
	if live {
		sec.WriteMessage(b)
	}
}

// handleGet queues a file another member asked for.
// communityID is the session that carried the request. A file limited to
// another community is refused even when the name is known.
// The bytes leave in runUpload when an upload slot is free, so this read loop stays short.
func (c *Client) handleGet(from, communityID string, payload []byte) {
	var req files.GetReq
	if err := json.Unmarshal(payload, &req); err != nil {
		return
	}
	if !acceptTransferName(req.Name) || req.Offset < 0 || req.Length < 0 {
		return
	}
	c.mu.RLock()
	meta, ok := c.fileIdx[req.Name]
	visible := ok && c.shareVisibleOn(meta.Community, communityID)
	c.mu.RUnlock()
	if !ok || !visible {
		return
	}
	// A row left over from an older index must not be sent.
	if files.SensitiveMeta(req.Name, meta) {
		return
	}
	if c.admitUpload(from, req.Name, meta.Path, req.Offset, req.Length, meta.Size) {
		go c.runUpload(from, req.Name)
	}
}

// noteUpload records progress of a file this peer is already sending.
// A missing row is ignored: creating one here would bypass the upload limit.
// gen must match the row, so a send retired by a newer GET cannot mark it done or failed.
// Speed is published only after speedWindow, from the bytes sent in that time.
func (c *Client) noteUpload(peerID, name string, offset, total int64, status string, justWrote int, gen int64) {
	key := peerID + "|" + name
	c.mu.Lock()
	defer c.mu.Unlock()
	up := c.uploads[key]
	if up == nil || up.Status != "active" || up.Gen != gen {
		return
	}
	up.Offset = offset
	if total > 0 {
		up.Total = total
	}
	up.Status = status
	if justWrote > 0 {
		noteTransferSpeed(up, offset-int64(justWrote), offset, time.Now())
	}
	if status != "active" {
		resetTransferSpeed(up)
	}
}

// handleBinaryData writes one block of a download this client asked for.
// A deleted or paused row is left alone, so a late block cannot recreate it or finish it.
// A block that does not continue at the current offset is ignored: it belongs to the
// stream that was paused, and the resumed request fills from the bytes already kept.
// Speed is published only after speedWindow, from the bytes received in that time.
func (c *Client) handleBinaryData(from, name string, offset int64, data []byte, eof bool) {
	key := from + "|" + name
	c.mu.Lock()
	dl := c.downloads[key]
	if dl == nil || dl.Status != "active" || (len(data) > 0 && offset != dl.Offset) {
		c.mu.Unlock()
		return
	}
	path := dl.Path
	expect := dl.Offset
	c.mu.Unlock()

	if len(data) > 0 {
		if err := writeDownloadChunk(path, offset, data); err != nil {
			return
		}
		now := time.Now()
		c.mu.Lock()
		dl = c.downloads[key]
		if dl == nil {
			c.mu.Unlock()
			if strings.HasSuffix(path, ".part") {
				os.Remove(path)
			}
			return
		}
		if dl.Status != "active" || dl.Offset != expect {
			c.mu.Unlock()
			return
		}
		dl.Offset = offset + int64(len(data))
		if noteTransferSpeed(dl, expect, dl.Offset, now) && dl.Speed > 0 {
			prev := c.peerScores[from]
			if prev == 0 {
				c.peerScores[from] = dl.Speed
			} else {
				c.peerScores[from] = (prev*3 + dl.Speed) / 4
			}
		}
		c.mu.Unlock()
	}
	if !eof {
		return
	}
	c.mu.Lock()
	dl = c.downloads[key]
	// The end frame must land on the next byte we still need. An earlier stream
	// can finish past a hole left by a pause; that end does not close the file.
	end := offset
	if len(data) > 0 {
		end = offset + int64(len(data))
	}
	if dl == nil || dl.Status != "active" || dl.Offset != end {
		c.mu.Unlock()
		return
	}
	final := strings.TrimSuffix(path, ".part")
	dl.Status = "done"
	dl.Path = final
	resetTransferSpeed(dl)
	c.mu.Unlock()
	if path != final {
		os.Rename(path, final)
	}
	log.Printf("download complete: %s from %s", name, shortID(from))
	c.notify("Téléchargement terminé", name)
	c.promoteDownloads()
}

// reassignStalled moves a stalled active download to a faster connected peer.
// The send happens after the lock is released: writeLimited needs that same lock.
// An interrupted row becomes queued when no slot is free, so it does not jump the limit.
func (c *Client) reassignStalled() {
	now := time.Now().Unix()
	c.mu.Lock()
	var connected []string
	for id, sec := range c.conns {
		if sec != nil && !c.relayMode[id] {
			connected = append(connected, id)
		}
	}
	if len(connected) == 0 {
		c.mu.Unlock()
		return
	}
	var jobs []downloadJob
	limit := transferSlots(c.config.MaxDownloads, defaultMaxDownloads)
	for key, dl := range c.downloads {
		if dl == nil || (dl.Status != "active" && dl.Status != "interrupted") {
			continue
		}
		_, stillConnected := c.conns[dl.PeerID]
		stalled := !stillConnected || c.relayMode[dl.PeerID] || (dl.LastData > 0 && now-dl.LastData > 45)
		if !stalled {
			continue
		}
		var newPeer string
		var best int64 = -1
		// The replacement must be reached in the same community as the
		// stalled source. Another session would ask for a file that
		// community may not be allowed to see.
		want := c.linkCommunity[dl.PeerID]
		for _, id := range connected {
			if id == dl.PeerID {
				continue
			}
			if want == "" || c.linkCommunity[id] != want {
				continue
			}
			sc := c.peerScores[id]
			if sc > best {
				best = sc
				newPeer = id
			}
		}
		if newPeer == "" {
			continue
		}
		remainingStart := dl.Offset
		remainingLen := dl.Total - remainingStart
		if dl.End > dl.Offset {
			span := dl.End - dl.Offset
			if span < remainingLen {
				remainingLen = span
			}
		}
		if remainingLen <= 0 {
			continue
		}
		if dl.Status != "active" && countTransfer(c.downloads, "active") >= limit {
			dl.Status = "queued"
			dl.QueuedAt = time.Now().UnixNano()
			continue
		}
		old := dl.PeerID
		delete(c.downloads, key)
		dl.PeerID = newPeer
		dl.Status = "active"
		dl.LastData = now
		resetTransferSpeed(dl)
		dl.Offset = remainingStart
		dl.End = remainingStart + remainingLen
		c.downloads[newPeer+"|"+dl.Name] = dl
		jobs = append(jobs, downloadJob{
			peer: newPeer, name: dl.Name, offset: remainingStart, length: remainingLen, conn: c.conns[newPeer],
		})
		log.Printf("reassigned %s [%d..] from %s → %s", dl.Name, remainingStart, shortID(old), shortID(newPeer))
	}
	c.mu.Unlock()
	for _, job := range jobs {
		c.sendDownloadGET(job)
	}
}

// resumePending starts queued downloads and uploads whose peers are connected again.
// A paused download stays paused. An interrupted one returns to the tail of the queue.
func (c *Client) resumePending() {
	c.mu.Lock()
	now := time.Now().UnixNano()
	for _, dl := range c.downloads {
		if dl != nil && dl.Status == "interrupted" {
			dl.Status = "queued"
			dl.QueuedAt = now
			resetTransferSpeed(dl)
		}
	}
	c.mu.Unlock()
	c.promoteDownloads()
	c.promoteUploads()
}

// handleDownloads returns the current transfer list.
func (c *Client) handleDownloads(w http.ResponseWriter, r *http.Request) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	now := time.Now()
	var list []*Download
	for _, d := range c.downloads {
		list = append(list, transferForUI(d, now))
	}
	json.NewEncoder(w).Encode(list)
}

// handleSearchResults returns the latest search hits.
func (c *Client) handleSearchResults(w http.ResponseWriter, r *http.Request) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(c.searchResults["latest"])
}

// handleSearchUI runs a local and peer search.
func (c *Client) handleSearchUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Query string `json:"query"`
		Kind  string `json:"kind"`
	}
	json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req)
	q, qok := acceptSearchQuery(req.Query)
	kind, kok := acceptSearchKind(req.Kind)
	c.mu.Lock()
	if !c.lastUISearch.IsZero() && time.Since(c.lastUISearch) < searchInterval {
		c.searchStatus = "slow"
		c.mu.Unlock()
		log.Printf("search ignored: too fast")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	c.lastUISearch = time.Now()
	c.searchResults["latest"] = nil
	if !qok || !kok {
		c.searchStatus = "need_query"
		c.searchQuery = ""
		c.searchKind = ""
		c.mu.Unlock()
		log.Printf("search rejected: query must be %d to %d characters and the type must be known", searchQueryMin, searchQueryMax)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	c.searchQuery = q
	c.searchKind = kind
	c.searchUntil = time.Now().Add(20 * time.Second)
	indexed := len(c.fileIdx)
	var fast, slow []string
	for id := range c.conns {
		if c.peerScores[id] > 100_000 { // >100 KB/s
			fast = append(fast, id)
		} else {
			slow = append(slow, id)
		}
	}
	c.mu.Unlock()

	local := c.searchLocal(q, kind)
	if len(local) > maxSearchHits {
		local = local[:maxSearchHits]
	}
	c.mu.Lock()
	for _, m := range local {
		c.searchResults["latest"] = append(c.searchResults["latest"], SearchHit{
			Name: m.Name, Size: m.Size, Hash: m.Hash, PeerID: c.identity.ID,
			Local: true, Path: m.Path,
		})
	}
	peers := len(fast) + len(slow)
	switch {
	case len(local) > 0:
		c.searchStatus = "ok"
	case indexed == 0 && peers == 0:
		c.searchStatus = "no_index"
	case peers == 0:
		c.searchStatus = "no_peers"
	default:
		c.searchStatus = "asked"
	}
	c.mu.Unlock()
	log.Printf("search %q: %d local hit(s), %d peer(s), %d indexed file(s)", q, len(local), peers, indexed)

	c.replaceSeenHits(q, kind)
	go c.refreshNetworkIndexes(q, kind)
	if peers == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	b, err := files.Encode("SEARCH", files.SearchReq{Query: q, Kind: kind})
	if err != nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	c.mu.RLock()
	for _, id := range fast {
		if sec, live := c.conns[id]; live {
			sec.WriteMessage(b)
		}
	}
	c.mu.RUnlock()
	go func() {
		time.Sleep(800 * time.Millisecond)
		c.mu.RLock()
		n := peerResultCount(c.searchResults["latest"])
		still := c.searchQuery == q
		c.mu.RUnlock()
		if !still || n >= minPeerHitsBeforeSlow {
			return
		}
		c.mu.RLock()
		for _, id := range slow {
			if sec, live := c.conns[id]; live {
				sec.WriteMessage(b)
			}
		}
		c.mu.RUnlock()
	}()
	w.WriteHeader(http.StatusNoContent)
}

// handleOpenLocation reveals one shared file.
func (c *Client) handleOpenLocation(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if err := c.revealLocation(req.Path); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleOpenDownloadFolder opens the folder of a received file.
func (c *Client) handleOpenDownloadFolder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if err := c.revealDownloadedFolder(req.Name); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleDownloadUI starts one download from connected peers.
func (c *Client) handleDownloadUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Peer  string   `json:"peer"`
		Peers []string `json:"peers"` // optional multi-source
		Name  string   `json:"name"`
		Size  int64    `json:"size"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if !acceptTransferName(req.Name) || req.Size < 0 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if len(req.Peers) > 1 {
		// Use only distinct, connected direct sources and cap fan-out so a
		// crafted local request cannot create unbounded transfer workers.
		c.mu.RLock()
		seen := make(map[string]bool, len(req.Peers))
		peers := make([]string, 0, min(len(req.Peers), maxDownloadSources))
		for _, id := range req.Peers {
			if !validHexID(id) || seen[id] || c.relayMode[id] {
				continue
			}
			if _, connected := c.conns[id]; !connected {
				continue
			}
			seen[id] = true
			peers = append(peers, id)
			if len(peers) == maxDownloadSources {
				break
			}
		}
		c.mu.RUnlock()
		if len(peers) == 0 {
			http.Error(w, "no connected direct sources", http.StatusServiceUnavailable)
			return
		}
		var accepted bool
		if len(peers) > 1 {
			accepted = c.startMultiDownload(req.Name, req.Size, peers)
		} else {
			accepted = c.startDownload(peers[0], req.Name, req.Size)
		}
		if !accepted {
			http.Error(w, "trop de téléchargements", http.StatusTooManyRequests)
			return
		}
	} else {
		peer := req.Peer
		if peer == "" && len(req.Peers) == 1 {
			peer = req.Peers[0]
		}
		if !validHexID(peer) {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		c.mu.RLock()
		if c.relayMode[peer] {
			c.mu.RUnlock()
			http.Error(w, "file sharing disabled in relay mode", http.StatusForbidden)
			return
		}
		c.mu.RUnlock()
		if !c.startDownload(peer, req.Name, req.Size) {
			http.Error(w, "trop de téléchargements", http.StatusTooManyRequests)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// searchQueryMin and searchQueryMax bound every search, local or from a peer.
// An empty query used to return the whole library.
// searchInterval spaces those searches. trigramThreshold is the library size
// at which name search switches to the trigram index.
const (
	searchQueryMin     = 2
	searchQueryMax     = 64
	maxSearchHits      = 256
	maxDownloadSources = 8
	searchInterval     = 4 * time.Second
	trigramThreshold   = 20480
	// minPeerHitsBeforeSlow is how many files other members must already
	// have offered before slower peers are left unasked. A file on this
	// computer is shown, but it is not one of these results.
	minPeerHitsBeforeSlow = 16
	// maxKeptPeerHits is how many offers from other members stay on screen.
	// Local files stay beside them and are not part of this budget.
	maxKeptPeerHits = 512
)
