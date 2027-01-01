package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"f2f/internal/files"
	"f2f/internal/session"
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
	c.handleSearchRespForSession(from, communityID, payload, nil)
}

// handleSearchRespForSession accepts search results only from the direct session
// that carried the corresponding request generation.
func (c *Client) handleSearchRespForSession(from, communityID string, payload []byte, sec *session.SecureConn) {
	var resp files.SearchResp
	if err := json.Unmarshal(payload, &resp); err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.filesDisabled || c.searchQuery == "" || time.Now().After(c.searchUntil) || !c.peerAdmittedLocked(from, communityID) || !c.directFrameAllowedLocked(from, communityID, sec) {
		return
	}
	generation, requested := c.searchPeerGeneration[communityID+"\x00"+from]
	if !requested || generation != c.searchGeneration {
		// A response is valid only for the request generation sent to this
		// exact peer and community. In particular, a rate-limited newer UI
		// request invalidates every older asynchronous response.
		return
	}
	key := "latest"
	accepted := make([]files.FileMeta, 0, len(resp.Files))
	for _, f := range resp.Files {
		if !c.shareVisibleOn(f.Community, communityID) {
			continue
		}
		if !peerHitOK(f, c.searchQuery, c.searchKind) {
			continue
		}
		accepted = append(accepted, f)
	}
	// The cap keeps the same files each time only after the answer is ordered.
	sortOfferedFiles(accepted)
	if len(accepted) > maxSearchHits {
		accepted = accepted[:maxSearchHits]
	}
	kept := 0
	for _, f := range accepted {
		c.searchResults[key] = append(c.searchResults[key], SearchHit{
			CommunityID: communityID,
			Name:        f.Name,
			Size:        f.Size,
			Hash:        f.Hash,
			PeerID:      from,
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
			// The cache entry alone is not permission to open a path: the
			// share or community scope must still be eligible now.
			if _, _, eligible := c.shareForMetaLocked(m); !eligible {
				continue
			}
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
	localName := name
	for _, download := range c.downloads {
		if download.Name == name && download.Status == "done" {
			completed = true
			if download.Path != "" {
				localName = filepath.Base(download.Path)
			}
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
	if localName == "" || filepath.Base(localName) != localName {
		return fmt.Errorf("nom de fichier refusé")
	}
	file := filepath.Join(dir, localName)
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

// downloadSourceAllowedLocked checks the community binding of a transfer
// source. A connected source must own a direct session for communityID and be
// currently admitted. An offline source may wait only when its known link or
// current member list identifies the same community.
// The caller must hold c.mu for reading.
func (c *Client) downloadSourceAllowedLocked(peerID, communityID string, requireDirect bool) bool {
	if !validHexID(peerID) || communityID == "" || c.relayModeFor(peerID, communityID) {
		return false
	}
	if _, ok := c.communityByID(communityID); !ok {
		return false
	}
	sec := c.conns[peerID]
	linked := c.linkCommunity[peerID]
	admitted := c.peerAdmittedLocked(peerID, communityID)
	if sec != nil {
		return linked == communityID && admitted
	}
	if requireDirect {
		return false
	}
	if linked != "" {
		return linked == communityID
	}
	return admitted
}

// startDownload queues one incoming file.
// A free slot and a direct connection start it; otherwise it waits.
// The bool is false when the name is refused or the waiting list is full.
func (c *Client) startDownload(peerID, communityID, name string, total int64) bool {
	return c.startDownloadHash(peerID, communityID, name, "", total)
}

// startDownloadHash queues one incoming file identified by name and hash.
// The hash selects the bytes when several shared files use the same name.
func (c *Client) startDownloadHash(peerID, communityID, name, hash string, total int64) bool {
	if !acceptTransferName(name) || total < 0 || !acceptDownloadHash(hash) {
		return false
	}
	c.mu.RLock()
	allowed := c.downloadSourceAllowedLocked(peerID, communityID, false)
	c.mu.RUnlock()
	if !allowed {
		return false
	}
	return c.enqueueDownloadHash(peerID, communityID, name, hash, total, -1, 0)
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

// nextDownloadGroup returns a process-unique identifier for one logical
// multi-source file. The identifier is local state, not a wire value.
func (c *Client) nextDownloadGroup() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.downloadGroupSeq++
	return fmt.Sprintf("multi-%d", c.downloadGroupSeq)
}

// multiDownloadRows divides total bytes across peers without creating empty
// or out-of-bounds ranges. When there are fewer bytes than peers, only the
// peers with a real byte range are returned.
func multiDownloadRows(total int64, peers []string) []downloadGroupRow {
	if total <= 0 || len(peers) == 0 {
		return nil
	}
	n := int64(len(peers))
	base := total / n
	remainder := total % n
	rows := make([]downloadGroupRow, 0, len(peers))
	var start int64
	for i, peerID := range peers {
		length := base
		if int64(i) < remainder {
			length++
		}
		if length <= 0 {
			continue
		}
		rows = append(rows, downloadGroupRow{peerID: peerID, offset: start, end: start + length})
		start += length
	}
	return rows
}

// startMultiDownload queues one range per peer.
// Each range uses one download slot. Peers past the limit wait.
// The bool is false when nothing was queued or the waiting list refused a range.
func (c *Client) startMultiDownload(communityID, name string, total int64, peers []string) bool {
	return c.startMultiDownloadHash(communityID, name, "", total, peers)
}

// startMultiDownloadHash queues one range per peer for the file selected by hash.
func (c *Client) startMultiDownloadHash(communityID, name, hash string, total int64, peers []string) bool {
	if !acceptTransferName(name) || total < 0 || len(peers) == 0 || !acceptDownloadHash(hash) {
		return false
	}
	// Bound and deduplicate here as well as in the HTTP handler: this function
	// is also used by internal callers and must not create unbounded workers.
	// Compare the deduplicated request with the allowed set, not with the raw
	// input: repeating a source must not make an otherwise valid request fail.
	unique := make([]string, 0, len(peers))
	seen := make(map[string]bool, len(peers))
	for _, peerID := range peers {
		if seen[peerID] {
			continue
		}
		seen[peerID] = true
		unique = append(unique, peerID)
	}
	if len(unique) == 0 || len(unique) > maxDownloadSources {
		return false
	}
	c.mu.RLock()
	allowed := make([]string, 0, len(unique))
	for _, peerID := range unique {
		if !c.downloadSourceAllowedLocked(peerID, communityID, true) {
			c.mu.RUnlock()
			return false
		}
		allowed = append(allowed, peerID)
	}
	c.mu.RUnlock()
	if len(allowed) == 0 {
		return false
	}
	peers = c.sortPeersByScore(allowed)
	if total == 0 {
		// A zero-length file has no ranges to distribute. Queue one ordinary
		// source and let the EOF completion path create the empty local file.
		return c.enqueueDownloadHash(peers[0], communityID, name, hash, 0, 0, 0)
	}
	group := c.nextDownloadGroup()
	rows := multiDownloadRows(total, peers)
	if len(rows) == 0 {
		return false
	}
	if !c.enqueueDownloadGroupBatchHash(communityID, name, hash, total, rows, group) {
		return false
	}
	for _, row := range rows {
		logFileNote(
			fmt.Sprintf("multi-source queued: %s [%d-%d] from %s", name, row.offset, row.end, shortID(row.peerID)),
			fmt.Sprintf("file receive from %s", shortID(row.peerID)),
		)
	}
	return true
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
	return c.allowPeerSearchForSession(from, "", nil)
}

// allowPeerSearchForSession binds the search rate-limit update to the direct
// session that carried the request, so a stale frame cannot consume the peer's
// next valid search opportunity.
func (c *Client) allowPeerSearchForSession(from, communityID string, sec *session.SecureConn) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.directFrameAllowedLocked(from, communityID, sec) {
		return false
	}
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
		for _, meta := range c.fileIdx {
			if files.SensitiveMeta(meta.Name, meta) {
				continue
			}
			if containsFold(meta.Name, query) && (kind == "" || fileKind(meta.Name) == kind) {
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
			for _, m := range c.nameIdx[name] {
				if !files.SensitiveMeta(name, m) {
					matches = append(matches, m)
				}
			}
		}
	}
	return matches
}

// localSearchHits returns only rows that still belong to a configured share.
// searchLocal is deliberately a pure index query; the UI uses this wrapper so
// removing a share immediately hides its stale rows instead of offering them
// as local files or opening them through a stale path.
func (c *Client) localSearchHits(query, kind string) []files.FileMeta {
	matches := c.searchLocal(query, kind)
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]files.FileMeta, 0, len(matches))
	for _, m := range matches {
		if _, _, ok := c.shareForMetaLocked(m); !ok {
			continue
		}
		out = append(out, m)
	}
	out = collapseSameHash(c.sharedDirsForIndexLocked(), out)
	sortLocalFiles(out)
	return out
}

// compareSearchName orders two file names the way a search matches them.
// Case is ignored first, then the stored spelling breaks a tie.
func compareSearchName(left, right string) int {
	foldedLeft, foldedRight := strings.ToLower(left), strings.ToLower(right)
	if foldedLeft < foldedRight {
		return -1
	}
	if foldedLeft > foldedRight {
		return 1
	}
	if left < right {
		return -1
	}
	if left > right {
		return 1
	}
	return 0
}

// sortLocalFiles orders files on this computer by name, then size, then path.
// The path breaks a tie when two folders contain the same name.
func sortLocalFiles(matches []files.FileMeta) {
	sort.Slice(matches, func(i, j int) bool {
		if order := compareSearchName(matches[i].Name, matches[j].Name); order != 0 {
			return order < 0
		}
		if matches[i].Size != matches[j].Size {
			return matches[i].Size < matches[j].Size
		}
		return matches[i].Path < matches[j].Path
	})
}

// sortOfferedFiles orders files offered to another member by name, then size,
// then hash. The local path is already removed from those rows.
func sortOfferedFiles(matches []files.FileMeta) {
	sort.Slice(matches, func(i, j int) bool {
		if order := compareSearchName(matches[i].Name, matches[j].Name); order != 0 {
			return order < 0
		}
		if matches[i].Size != matches[j].Size {
			return matches[i].Size < matches[j].Size
		}
		return matches[i].Hash < matches[j].Hash
	})
}

// searchHitKind groups one hit with the list that paints it: local files,
// live offers, then names copied from a recent server index.
func searchHitKind(hit SearchHit) int {
	if hit.Local {
		return 0
	}
	if hit.Seen {
		return 2
	}
	return 1
}

// sortSearchHitsForUI orders one search snapshot for the three result lists.
// Local rows follow name, size, and path. Other rows follow community,
// name, size, hash, and peer id, so a grouped line lists its sources in
// peer-id order. The stored slice keeps arrival order: trimSearchResults
// drops the oldest live offers from that order.
func sortSearchHitsForUI(hits []SearchHit) {
	sort.Slice(hits, func(i, j int) bool {
		left, right := hits[i], hits[j]
		if leftKind, rightKind := searchHitKind(left), searchHitKind(right); leftKind != rightKind {
			return leftKind < rightKind
		}
		if left.Local {
			if order := compareSearchName(left.Name, right.Name); order != 0 {
				return order < 0
			}
			if left.Size != right.Size {
				return left.Size < right.Size
			}
			return left.Path < right.Path
		}
		if left.CommunityID != right.CommunityID {
			return left.CommunityID < right.CommunityID
		}
		if order := compareSearchName(left.Name, right.Name); order != 0 {
			return order < 0
		}
		if left.Size != right.Size {
			return left.Size < right.Size
		}
		if left.Hash != right.Hash {
			return left.Hash < right.Hash
		}
		return left.PeerID < right.PeerID
	})
}

// searchHitsForUI copies the stored hits and orders that copy for display.
func searchHitsForUI(hits []SearchHit) []SearchHit {
	out := append([]SearchHit(nil), hits...)
	if out == nil {
		out = []SearchHit{}
	}
	sortSearchHitsForUI(out)
	return out
}

// filesAllowed reports whether the administrator still allows file search and sharing.
// A missing server flag leaves the feature on. The caller must not hold c.mu.
func (c *Client) filesAllowed() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return !c.filesDisabled
}

// handleSearch answers one peer search with the files visible in communityID.
// The session does not name a second community, and a folder limited to
// another community must not appear in this answer.
func (c *Client) handleSearch(from, communityID string, payload []byte) {
	c.handleSearchForSession(from, communityID, payload, nil)
}

// handleSearchForSession answers a search only on the direct session that
// carried the request, including after any rate-limit or index work.
func (c *Client) handleSearchForSession(from, communityID string, payload []byte, sec *session.SecureConn) {
	if !c.filesAllowed() {
		return
	}
	var req files.SearchReq
	if err := json.Unmarshal(payload, &req); err != nil {
		return
	}
	c.mu.RLock()
	admitted := c.peerAdmittedLocked(from, communityID) && c.directFrameAllowedLocked(from, communityID, sec)
	c.mu.RUnlock()
	if !admitted {
		return
	}
	if !c.allowPeerSearchForSession(from, communityID, sec) {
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
	if !c.peerAdmittedLocked(from, communityID) || !c.directFrameAllowedLocked(from, communityID, sec) {
		c.mu.RUnlock()
		return
	}
	currentSec := c.directConnForCommunityLocked(from, communityID)
	c.mu.RUnlock()
	if currentSec != nil {
		// A response is written only on the session that carried the request.
		// A link opened for another community must not receive these names.
		c.writeDirectMessage(from, communityID, currentSec, b)
	}
}

// handleGet queues a file another member asked for.
// communityID is the session that carried the request. A file limited to
// another community is refused even when the name is known.
// The bytes leave in runUpload when an upload slot is free, so this read loop stays short.
func (c *Client) handleGet(from, communityID string, payload []byte) {
	c.handleGetForSession(from, communityID, payload, nil)
}

// handleGetForSession queues an upload only for the direct session that carried
// the GET. The upload admission itself rechecks that exact session.
func (c *Client) handleGetForSession(from, communityID string, payload []byte, sec *session.SecureConn) {
	if !c.filesAllowed() {
		return
	}
	var req files.GetReq
	if err := json.Unmarshal(payload, &req); err != nil {
		return
	}
	if !acceptTransferName(req.Name) || req.Offset < 0 || req.Length < 0 || !acceptDownloadHash(req.Hash) {
		return
	}
	c.mu.RLock()
	admitted := c.peerAdmittedLocked(from, communityID)
	direct := c.directConnForCommunityLocked(from, communityID) != nil && c.directFrameAllowedLocked(from, communityID, sec)
	dirs := c.sharedDirsForIndexLocked()
	meta, ok := fileMetaForGet(c.fileIdx, dirs, req.Name, req.Hash, communityID, c.shareVisibleOn)
	visible := ok && c.shareVisibleOn(meta.Community, communityID)
	c.mu.RUnlock()
	if !admitted || !direct {
		return
	}
	if !ok || !visible {
		return
	}
	// A row left over from an older index must not be sent.
	if files.SensitiveMeta(req.Name, meta) {
		return
	}
	root, rel, ok := c.validatedShare(meta)
	if !ok {
		return
	}
	c.mu.RLock()
	stillAllowed := c.peerAdmittedLocked(from, communityID) && c.directConnForCommunityLocked(from, communityID) != nil && c.directFrameAllowedLocked(from, communityID, sec)
	c.mu.RUnlock()
	if !stillAllowed {
		return
	}
	if ok, gen := c.admitUploadAtMetadataForSession(from, communityID, req.Name, root, rel, meta.Path, req.Offset, req.Length, meta.Size, meta.Mtime, meta.Hash, sec); ok {
		go c.runUploadForGenerationAndSession(from, communityID, req.Name, gen, sec)
	}
}

// noteUpload records progress of a file this peer is already sending.
// A missing row is ignored: creating one here would bypass the upload limit.
// gen must match the row, so a send retired by a newer GET cannot mark it done or failed.
// Speed is published only after speedWindow, from the bytes sent in that time.
func (c *Client) noteUpload(peerID, communityID, name string, offset, total int64, status string, justWrote int, gen int64) {
	key := peerID + "|" + name
	c.mu.Lock()
	defer c.mu.Unlock()
	up := c.uploads[key]
	if communityID == "" || up == nil || up.Status != "active" || up.CommunityID != communityID || up.Gen != gen {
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

// downloadRangeComplete reports whether one source has received its complete
// assigned range. A ranged row must reach End; an ordinary row must reach Total.
func downloadRangeComplete(dl *Download) bool {
	if dl == nil || dl.Total < 0 || dl.Offset < 0 || dl.Offset > dl.Total || dl.End < 0 || dl.End > dl.Total {
		return false
	}
	if dl.End > 0 {
		return dl.Offset == dl.End
	}
	return dl.Offset == dl.Total
}

// downloadGroupCompleteLocked checks every row in a logical multi-source
// download. The caller holds c.mu and downloadWriteMu, so no chunk write or
// final rename can overlap this check.
func (c *Client) downloadGroupCompleteLocked(dl *Download) bool {
	if !downloadRangeComplete(dl) {
		return false
	}
	if dl.Group == "" {
		return true
	}
	found := 0
	for _, other := range c.downloads {
		if other == nil || other.Group != dl.Group {
			continue
		}
		found++
		if dl.GroupSize > 0 && other.GroupSize != dl.GroupSize {
			return false
		}
		if other.Name != dl.Name || other.CommunityID != dl.CommunityID || other.Path != dl.Path || other.Total != dl.Total {
			return false
		}
		if other.Status == "error" || !downloadRangeComplete(other) {
			return false
		}
	}
	if dl.GroupSize > 0 && found != dl.GroupSize {
		return false
	}
	return found > 0
}

// downloadPathInUseLocked reports whether another row still uses a partial
// path. The caller holds c.mu; it is used before removing an orphaned file.
func (c *Client) downloadPathInUseLocked(path string) bool {
	for _, other := range c.downloads {
		if other != nil && other.Path == path {
			return true
		}
	}
	return false
}

// handleBinaryData writes one block of a download this client asked for.
// A deleted or paused row is left alone, so a late block cannot recreate it or finish it.
// A block that does not continue at the current offset is ignored: it belongs to the
// stream that was paused, and the resumed request fills from the bytes already kept.
// Speed is published only after speedWindow, from the bytes received in that time.
// A multi-source file is renamed only after every source range is present.
func (c *Client) handleBinaryData(from, communityID, name string, offset int64, data []byte, eof bool) {
	c.handleBinaryDataForSession(from, communityID, name, offset, data, eof, nil)
}

// handleBinaryDataForSession writes a block only while the direct session that
// carried it is current. The client write lock is held across the filesystem
// write and the offset/publication update: a replacement session therefore
// cannot slip between the check, the write, and the state transition.
func (c *Client) handleBinaryDataForSession(from, communityID, name string, offset int64, data []byte, eof bool, sec *session.SecureConn) {
	if communityID == "" || offset < 0 {
		return
	}
	c.downloadWriteMu.Lock()
	promote := false
	completed := false
	c.mu.Lock()
	key := c.downloadKeyForFrameLocked(from, name)
	defer func() {
		c.mu.Unlock()
		c.downloadWriteMu.Unlock()
		if completed {
			c.notify("Téléchargement terminé", name)
			c.noteSharedDownload()
		}
		if promote {
			c.promoteDownloads()
		}
	}()

	dl := c.downloads[key]
	if !c.directFrameAllowedLocked(from, communityID, sec) {
		return
	}
	if dl != nil && dl.CommunityID == communityID && dl.PeerID == from && c.peerAdmittedLocked(from, communityID) && !c.downloadPathSafeLocked(dl) {
		// A corrupt or legacy row must not turn a peer frame into an arbitrary
		// filesystem write. Fail the row instead of leaving it active forever.
		dl.Status = "error"
		dl.RangeDone = false
		resetTransferSpeed(dl)
		promote = true
		return
	}
	if dl == nil || dl.CommunityID != communityID || !c.peerAdmittedLocked(from, communityID) || dl.Status != "active" || dl.RangeDone || (len(data) > 0 && offset != dl.Offset) || dl.Total < 0 || dl.Offset < 0 || dl.Offset > dl.Total || dl.End < 0 || dl.End > dl.Total {
		return
	}
	path := dl.Path
	expect := dl.Offset
	original := dl
	if len(data) > 0 && (int64(len(data)) > dl.Total-offset || (dl.End > 0 && (dl.End < offset || int64(len(data)) > dl.End-offset))) {
		return
	}

	if len(data) > 0 {
		if err := writeDownloadChunk(path, offset, data); err != nil {
			current := c.downloads[key]
			if current == dl && current.CommunityID == communityID && current.Offset == expect && c.directFrameAllowedLocked(from, communityID, sec) {
				current.Status = "error"
				current.RangeDone = false
				resetTransferSpeed(current)
				promote = true
			}
			return
		}
		now := time.Now()
		dl = c.downloads[key]
		if dl != original || dl == nil || dl.CommunityID != communityID || !c.directFrameAllowedLocked(from, communityID, sec) {
			orphan := dl == nil && c.downloadPathSafeLocked(original) && !c.downloadPathInUseLocked(path)
			if orphan {
				_ = os.Remove(path)
			}
			return
		}
		if !c.downloadPathSafeLocked(dl) {
			dl.Status = "error"
			dl.RangeDone = false
			resetTransferSpeed(dl)
			promote = true
			return
		}
		if dl.Status != "active" || dl.RangeDone || dl.Offset != expect || !c.peerAdmittedLocked(from, communityID) {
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
	}
	if !eof {
		return
	}
	dl = c.downloads[key]
	// The end frame must land on the next byte we still need. An earlier stream
	// can finish past a hole left by a pause; that end does not close the file.
	end := offset
	if len(data) > 0 {
		end = offset + int64(len(data))
	}
	if dl != original || dl == nil || dl.CommunityID != communityID || !c.peerAdmittedLocked(from, communityID) || !c.directFrameAllowedLocked(from, communityID, sec) || dl.Status != "active" || dl.RangeDone || dl.Offset != end {
		return
	}
	expectedEnd := dl.Total
	if dl.End > 0 {
		expectedEnd = dl.End
	}
	if end != expectedEnd || !downloadRangeComplete(dl) {
		// An early EOF is a failed source, not a completed file. Keep the
		// partial bytes for a later retry and release this source's slot.
		dl.Status = "error"
		dl.RangeDone = false
		resetTransferSpeed(dl)
		promote = true
		return
	}
	if !c.downloadGroupCompleteLocked(dl) {
		if dl.Group != "" && downloadRangeComplete(dl) {
			// This source is finished, but other ranges are not. Park the row
			// so it frees its slot without ever publishing a partial file.
			dl.Status = "paused"
			dl.RangeDone = true
			resetTransferSpeed(dl)
			promote = true
		}
		return
	}

	// The final name is the remote basename, not the partial path with a
	// suffix removed. Partial paths are request-specific, so "foo.part" and
	// "foo" can never alias one another. Recheck the name here as well: a row
	// left by an older client must not publish outside the download directory.
	failPublication := func() {
		for _, other := range c.downloads {
			if other == dl || (dl.Group != "" && other != nil && other.Group == dl.Group) {
				other.Status = "error"
				other.RangeDone = false
				resetTransferSpeed(other)
			}
		}
		promote = true
	}
	if !c.downloadPathSafeLocked(dl) {
		failPublication()
		return
	}
	finalBase := freeDownloadName(filepath.Dir(path), filepath.Base(dl.Name), dl.Hash)
	final := filepath.Join(filepath.Dir(path), finalBase)
	if path == final {
		// A row that aliases its destination must never bypass the length and
		// no-overwrite checks below.
		failPublication()
		return
	}
	var renameErr error
	if dl.Total == 0 {
		renameErr = ensureEmptyDownloadFile(path)
	}
	if renameErr == nil {
		// Offsets prove which ranges were acknowledged, not the final file
		// length. Reject stale trailing bytes or a sparse/incomplete partial
		// before it can be published under the user's final name.
		var info os.FileInfo
		info, renameErr = files.RegularFileInfo(filepath.Dir(path), filepath.Base(path))
		if renameErr == nil && info.Size() != dl.Total {
			renameErr = errors.New("download partial length does not match its ranges")
		}
	}
	if renameErr == nil {
		// Length alone does not prove the bytes. Recalculate SHA-256 before
		// the partial file is published under the user's final name.
		sum, _, hashErr := files.HashRegular(filepath.Dir(path), filepath.Base(path))
		if hashErr != nil {
			renameErr = hashErr
		} else if dl.Hash == "" || !strings.EqualFold(sum, dl.Hash) {
			renameErr = errors.New("download hash does not match the offered file")
		}
	}
	if renameErr == nil {
		renameErr = files.RenameWithin(filepath.Dir(path), filepath.Base(path), finalBase)
	}
	if renameErr != nil {
		// Do not overwrite an existing destination or leave rows that claim
		// the file is complete when the rename failed.
		failPublication()
		return
	}
	for _, other := range c.downloads {
		if other == dl || (dl.Group != "" && other != nil && other.Group == dl.Group) {
			other.Status = "done"
			other.Path = final
			other.RangeDone = false
			resetTransferSpeed(other)
		}
	}
	completed = true
	promote = true
	logFileReceive(from, name, "complete")
}

// reassignStalled moves a stalled active download to a faster connected peer.
// The send happens after the lock is released: writeLimited needs that same lock.
// An interrupted row becomes queued when no slot is free, so it does not jump the limit.
func (c *Client) reassignStalled() {
	now := time.Now().Unix()
	c.downloadWriteMu.Lock()
	writeLocked := true
	defer func() {
		if writeLocked {
			c.downloadWriteMu.Unlock()
		}
	}()
	c.mu.Lock()
	connected := make(map[string]bool, len(c.conns))
	for id, sec := range c.conns {
		communityID := c.linkCommunity[id]
		if sec != nil && !c.relayModeFor(id, communityID) && communityID != "" && c.peerAdmittedLocked(id, communityID) {
			connected[transferConnectionKey(id, communityID)] = true
		}
	}
	if len(connected) == 0 {
		c.mu.Unlock()
		return
	}
	var jobs []downloadJob
	limit := transferSlots(c.config.MaxDownloads, defaultMaxDownloads)
	for key, dl := range c.downloads {
		if dl == nil || dl.CommunityID == "" || dl.RangeDone || (dl.Status != "active" && dl.Status != "interrupted") {
			continue
		}
		want := dl.CommunityID
		stillConnected := connected[transferConnectionKey(dl.PeerID, want)]
		stalled := !stillConnected || (dl.LastData > 0 && now-dl.LastData > 45)
		if !stalled {
			continue
		}
		var newPeer string
		var best int64 = -1
		// The replacement must be reached in the same community as the
		// stalled source. Another session would ask for a file that
		// community may not be allowed to see.
		for id := range c.conns {
			if id == dl.PeerID || c.linkCommunity[id] != want || !connected[transferConnectionKey(id, want)] {
				continue
			}
			newKey := downloadMapKey(id, dl.Name, dl.Hash)
			if existing := c.downloads[newKey]; existing != nil {
				// Never overwrite a done, error, or unrelated row while
				// moving this one. The next reassignment pass can retry.
				continue
			}
			if downloadNameBusyLocked(c.downloads, id, dl.Name, dl) {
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
		rangeEnd := dl.Total
		if dl.End > 0 {
			rangeEnd = dl.End
		}
		remainingLen := rangeEnd - remainingStart
		if remainingStart < 0 || remainingLen <= 0 || rangeEnd > dl.Total {
			// A fully received range still needs its EOF. Never expand it
			// into another source's range or issue a zero-length data GET.
			dl.Status = "error"
			dl.RangeDone = false
			resetTransferSpeed(dl)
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
		dl.End = rangeEnd
		c.downloads[downloadMapKey(newPeer, dl.Name, dl.Hash)] = dl
		jobs = append(jobs, downloadJob{
			peer: newPeer, community: want, name: dl.Name, offset: remainingStart, length: remainingLen, conn: c.conns[newPeer], row: dl,
		})
		logFileNote(
			fmt.Sprintf("reassigned %s [%d..] from %s → %s", dl.Name, remainingStart, shortID(old), shortID(newPeer)),
			fmt.Sprintf("file receive from %s", shortID(newPeer)),
		)
	}
	c.mu.Unlock()
	c.downloadWriteMu.Unlock()
	writeLocked = false
	for _, job := range jobs {
		c.sendDownloadGET(job)
	}
}

// resumePending starts queued downloads and uploads whose peers are connected again.
// A paused download stays paused. An interrupted one returns to the tail of the queue.
func (c *Client) resumePending() {
	defer recoverP2P("resume pending")
	c.downloadWriteMu.Lock()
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
	c.downloadWriteMu.Unlock()
	c.promoteDownloads()
	c.promoteUploads()
}

// handleDownloads returns the current transfer list.
func (c *Client) handleDownloads(w http.ResponseWriter, r *http.Request) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(downloadsForUI(c.downloads, time.Now()))
}

// handleSearchResults returns the latest search hits.
func (c *Client) handleSearchResults(w http.ResponseWriter, r *http.Request) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(searchHitsForUI(c.searchResults["latest"]))
}

// searchTarget identifies one direct session and the community it serves.
type searchTarget struct {
	peerID      string
	communityID string
}

// markSearchRequest records the generation sent to one exact peer/community.
// The response handler requires this entry, so an unsolicited or older reply
// cannot append results after a newer UI search.
func (c *Client) markSearchRequest(target searchTarget, generation uint64) bool {
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	configGeneration := c.configGeneration
	c.mu.RUnlock()
	return c.markSearchRequestForConfig(target, generation, comms, server, configGeneration)
}

// markSearchRequestForConfig records a request only while its configuration
// snapshot is still current, so a rejoined community cannot inherit old replies.
func (c *Client) markSearchRequestForConfig(target searchTarget, generation uint64, comms []CommunityConfig, server string, configGeneration uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.searchGeneration != generation || c.searchQuery == "" ||
		!c.communitySnapshotCurrentLocked(comms, server, configGeneration) {
		return false
	}
	if c.searchPeerGeneration == nil {
		c.searchPeerGeneration = make(map[string]uint64)
	}
	c.searchPeerGeneration[target.communityID+"\x00"+target.peerID] = generation
	return true
}

// writeSearchTarget sends a search only on a currently admitted direct session
// owned by target.communityID. It never falls back to another community's link.
func (c *Client) writeSearchTarget(target searchTarget, payload []byte) {
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	configGeneration := c.configGeneration
	c.mu.RUnlock()
	c.writeSearchTargetForConfig(target, payload, comms, server, configGeneration)
}

// writeSearchTargetForConfig also verifies the snapshot immediately before the
// direct write; the connection and community admission are checked under c.mu.
func (c *Client) writeSearchTargetForConfig(target searchTarget, payload []byte, comms []CommunityConfig, server string, configGeneration uint64) {
	c.mu.RLock()
	if c.filesDisabled || !c.communitySnapshotCurrentLocked(comms, server, configGeneration) {
		c.mu.RUnlock()
		return
	}
	sec := c.directConnForCommunityLocked(target.peerID, target.communityID)
	c.mu.RUnlock()
	if sec != nil {
		c.writeDirectMessage(target.peerID, target.communityID, sec, payload)
	}
}

// handleSearchUI runs a local and peer search.
func (c *Client) handleSearchUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if !c.filesAllowed() {
		http.Error(w, "recherche et partage de fichiers désactivés", http.StatusForbidden)
		return
	}
	var req struct {
		Query string `json:"query"`
		Kind  string `json:"kind"`
	}
	if err := decodeJSON(r, 4096, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	q, qok := acceptSearchQuery(req.Query)
	kind, kok := acceptSearchKind(req.Kind)
	c.mu.Lock()
	// Every new request invalidates older asynchronous work, including a
	// request refused by the rate limiter. Otherwise an old refresh can append
	// results after the page has moved to a different query or kind.
	c.searchGeneration++
	generation := c.searchGeneration
	c.searchResults["latest"] = nil
	c.searchPeerGeneration = make(map[string]uint64)
	c.searchQuery = ""
	c.searchKind = ""
	c.searchUntil = time.Time{}
	if !c.lastUISearch.IsZero() && time.Since(c.lastUISearch) < searchInterval {
		c.searchStatus = "slow"
		c.mu.Unlock()
		log.Printf("search ignored: too fast")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	c.lastUISearch = time.Now()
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
	var fast, slow []searchTarget
	for id := range c.conns {
		communityID := c.linkCommunity[id]
		if communityID == "" || c.relayModeFor(id, communityID) || c.directConnForCommunityLocked(id, communityID) == nil {
			continue
		}
		target := searchTarget{peerID: id, communityID: communityID}
		if c.peerScores[id] > 100_000 { // >100 KB/s
			fast = append(fast, target)
		} else {
			slow = append(slow, target)
		}
	}
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	configGeneration := c.configGeneration
	c.mu.Unlock()

	local := c.localSearchHits(q, kind)
	if len(local) > maxSearchHits {
		local = local[:maxSearchHits]
	}
	c.mu.Lock()
	if c.searchGeneration != generation || c.searchQuery != q || c.searchKind != kind ||
		!c.communitySnapshotCurrentLocked(comms, server, configGeneration) {
		c.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	for _, m := range local {
		communityID := m.Community
		if communityID != "" {
			if id, ok := canonicalCommunityScope(c.config.Communities, communityID); ok {
				communityID = id
			} else {
				communityID = ""
			}
		}
		c.searchResults["latest"] = append(c.searchResults["latest"], SearchHit{
			CommunityID: communityID, Name: m.Name, Size: m.Size, Hash: m.Hash, PeerID: c.identity.ID,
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

	c.replaceSeenHitsForConfig(q, kind, generation, comms, server, configGeneration)
	go c.refreshNetworkIndexesForConfig(q, kind, generation, comms, server, configGeneration)
	if peers == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	b, err := files.Encode("SEARCH", files.SearchReq{Query: q, Kind: kind})
	if err != nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	for _, target := range fast {
		if c.markSearchRequestForConfig(target, generation, comms, server, configGeneration) {
			c.writeSearchTargetForConfig(target, b, comms, server, configGeneration)
		}
	}
	go func() {
		time.Sleep(800 * time.Millisecond)
		c.mu.RLock()
		n := peerResultCount(c.searchResults["latest"])
		still := c.searchGeneration == generation && c.searchQuery == q && c.searchKind == kind &&
			c.communitySnapshotCurrentLocked(comms, server, configGeneration)
		c.mu.RUnlock()
		if !still || n >= minPeerHitsBeforeSlow {
			return
		}
		for _, target := range slow {
			if c.markSearchRequestForConfig(target, generation, comms, server, configGeneration) {
				c.writeSearchTargetForConfig(target, b, comms, server, configGeneration)
			}
		}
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
	if err := decodeJSON(r, 4096, &req); err != nil {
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
	if err := decodeJSON(r, 4096, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if err := c.revealDownloadedFolder(req.Name); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// resolveDownloadCommunityLocked determines the community for a download
// request. New pages send it explicitly; the fallback accepts only one
// unambiguous community from the known link or matching search hits.
// The caller must hold c.mu for reading.
func (c *Client) resolveDownloadCommunityLocked(peer string, peers []string, name, requested string) (string, bool) {
	if requested != "" {
		comm, ok := c.communityByIDOrName(requested)
		if !ok {
			return "", false
		}
		return comm.ID, true
	}
	candidates := make(map[string]bool)
	add := func(id string) {
		if id == "" {
			return
		}
		if _, ok := c.communityByID(id); ok {
			candidates[id] = true
		}
	}
	if peer != "" {
		add(c.linkCommunity[peer])
	}
	for _, id := range peers {
		add(c.linkCommunity[id])
	}
	for _, hit := range c.searchResults["latest"] {
		if hit.Name != name || hit.CommunityID == "" {
			continue
		}
		if peer != "" && hit.PeerID != peer {
			continue
		}
		if len(peers) > 0 {
			found := false
			for _, id := range peers {
				if hit.PeerID == id {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		add(hit.CommunityID)
	}
	if len(candidates) != 1 {
		return "", false
	}
	for id := range candidates {
		return id, true
	}
	return "", false
}

// handleDownloadUI starts one download from connected peers.
func (c *Client) handleDownloadUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if !c.filesAllowed() {
		http.Error(w, "recherche et partage de fichiers désactivés", http.StatusForbidden)
		return
	}
	var req struct {
		Community string   `json:"community"`
		Peer      string   `json:"peer"`
		Peers     []string `json:"peers"` // optional multi-source
		Name      string   `json:"name"`
		Hash      string   `json:"hash"`
		Size      int64    `json:"size"`
	}
	if err := decodeJSON(r, 4096, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if !acceptTransferName(req.Name) || req.Size < 0 || !acceptDownloadHash(req.Hash) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	peer := req.Peer
	if peer == "" && len(req.Peers) == 1 {
		peer = req.Peers[0]
	}
	c.mu.RLock()
	communityID, ok := c.resolveDownloadCommunityLocked(peer, req.Peers, req.Name, req.Community)
	relay := c.relayModeFor(peer, communityID)
	c.mu.RUnlock()
	if !ok || (peer != "" && !validHexID(peer)) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if len(req.Peers) > 1 {
		if !c.startMultiDownloadHash(communityID, req.Name, req.Hash, req.Size, req.Peers) {
			http.Error(w, "trop de téléchargements", http.StatusTooManyRequests)
			return
		}
	} else {
		if !validHexID(peer) {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if relay {
			http.Error(w, "file sharing disabled in relay mode", http.StatusForbidden)
			return
		}
		if !c.startDownloadHash(peer, communityID, req.Name, req.Hash, req.Size) {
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
