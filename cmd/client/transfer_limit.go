package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"f2f/internal/files"
	"f2f/internal/session"
)

// defaultMaxDownloads and defaultMaxUploads are the simultaneous transfers
// used when the settings are empty. Further files wait instead of starting.
const (
	defaultMaxDownloads = 4
	defaultMaxUploads   = 2
	// maxTransferSlots is the highest value the settings accept.
	maxTransferSlots = 32
	// maxQueuedTransfers bounds waiting, active, and paused rows so a loop
	// of requests cannot grow the maps without limit.
	maxQueuedTransfers = 256
	// maxUploadMBps is the highest upload cap the settings accept, in
	// mebibytes per second. The floor is 1: a slower cap is refused so a
	// send cannot occupy a peer's download slot while moving less than one
	// 512 KiB chunk per second. The burst is one second of the cap, which
	// at 1 MiB/s is large enough to accept that chunk.
	maxUploadMBps = 1024
	// speedWindow is how long a transfer waits before publishing a speed.
	// Two seconds matches the interface refresh and covers several 512 KiB blocks.
	speedWindow = 2 * time.Second
)

// noteTransferSpeed records one block and publishes a speed after speedWindow.
// startOff is the offset before the block, endOff the offset after it.
// The first block only opens the window, so Speed stays 0 until two seconds
// of bytes have been counted. The clock keeps fractions of a second.
// The bool is true when a new speed was published.
func noteTransferSpeed(dl *Download, startOff, endOff int64, now time.Time) bool {
	if dl == nil {
		return false
	}
	dl.LastData = now.Unix()
	dl.lastByte = now
	if dl.speedAt.IsZero() {
		dl.speedAt = now
		dl.speedOff = startOff
		return false
	}
	elapsed := now.Sub(dl.speedAt)
	if elapsed < speedWindow {
		return false
	}
	moved := endOff - dl.speedOff
	if moved < 0 {
		moved = 0
	}
	sec := elapsed.Seconds()
	if sec <= 0 {
		return false
	}
	dl.Speed = int64(float64(moved) / sec)
	dl.speedAt = now
	dl.speedOff = endOff
	return true
}

// resetTransferSpeed clears the published speed and the measurement window.
// Pause, resume, failure, and a finished file must not keep an old figure.
func resetTransferSpeed(dl *Download) {
	if dl == nil {
		return
	}
	dl.Speed = 0
	dl.speedAt = time.Time{}
	dl.speedOff = 0
	dl.lastByte = time.Time{}
}

// transferForUI copies one transfer for the interface.
// An active row whose last block is older than speedWindow shows speed 0,
// so a stalled transfer does not keep the previous figure.
func transferForUI(dl *Download, now time.Time) *Download {
	if dl == nil {
		return nil
	}
	cp := *dl
	if cp.Status == "active" && !cp.lastByte.IsZero() && now.Sub(cp.lastByte) > speedWindow {
		cp.Speed = 0
	}
	return &cp
}

// transferSlots returns how many transfers of one kind may run at once.
// Zero or negative uses fallback. Values above maxTransferSlots are cut.
func transferSlots(configured, fallback int) int {
	if configured <= 0 {
		configured = fallback
	}
	if configured > maxTransferSlots {
		configured = maxTransferSlots
	}
	return configured
}

// trimFinishedTransfers drops completed rows once the map is past the waiting bound.
// Done and error entries are history. They must not grow the map without limit.
// Paused, queued, interrupted, and active rows stay: the user can still resume
// or delete them. A multi-source group is removed only when every row is terminal;
// deleting one failed row while another row remains could make the file look complete.
func trimFinishedTransfers(items map[string]*Download) {
	if len(items) <= maxQueuedTransfers {
		return
	}
	groupTerminal := make(map[string]bool)
	for _, dl := range items {
		if dl == nil || dl.Group == "" {
			continue
		}
		if _, seen := groupTerminal[dl.Group]; !seen {
			groupTerminal[dl.Group] = true
		}
		if dl.Status != "done" && dl.Status != "error" {
			groupTerminal[dl.Group] = false
		}
	}
	for key, dl := range items {
		if dl == nil {
			delete(items, key)
			continue
		}
		if dl.Group == "" {
			if dl.Status == "done" || dl.Status == "error" {
				delete(items, key)
			}
			continue
		}
		if groupTerminal[dl.Group] {
			delete(items, key)
		}
	}
}

// countTransfer reports how many rows have status.
func countTransfer(items map[string]*Download, status string) int {
	n := 0
	for _, dl := range items {
		if dl != nil && dl.Status == status && !(status == "active" && dl.RangeDone) {
			n++
		}
	}
	return n
}

// pickDownloadsToStart chooses the oldest queued downloads that can run
// without passing limit. A paused row is not queued, so it is skipped and
// the files behind it still start. A queued file whose peer is not connected
// is also skipped and does not hold the slots of the files after it.
func pickDownloadsToStart(items map[string]*Download, active, limit int, connected map[string]bool) []*Download {
	free := limit - active
	if free <= 0 {
		return nil
	}
	queued := make([]*Download, 0, len(items))
	for _, dl := range items {
		if dl == nil || dl.Status != "queued" || dl.RangeDone {
			continue
		}
		// A direct session belongs to one community. A row in another
		// community must never become runnable merely because the peer has
		// some other direct session open.
		if !connected[transferConnectionKey(dl.PeerID, dl.CommunityID)] {
			continue
		}
		queued = append(queued, dl)
	}
	sort.Slice(queued, func(i, j int) bool {
		if queued[i].QueuedAt == queued[j].QueuedAt {
			if queued[i].Name == queued[j].Name {
				return queued[i].PeerID < queued[j].PeerID
			}
			return queued[i].Name < queued[j].Name
		}
		return queued[i].QueuedAt < queued[j].QueuedAt
	})
	busy := make(map[string]bool, len(items))
	for _, dl := range items {
		if dl != nil && dl.Status == "active" && !dl.RangeDone {
			busy[dl.PeerID+"\x00"+dl.Name] = true
		}
	}
	picked := make([]*Download, 0, free)
	for _, dl := range queued {
		nameKey := dl.PeerID + "\x00" + dl.Name
		if busy[nameKey] {
			// Frames carry the name, not the hash. Starting a second hash
			// of the same name from the same peer would mix the two streams.
			continue
		}
		busy[nameKey] = true
		picked = append(picked, dl)
		if len(picked) == free {
			break
		}
	}
	return picked
}

// downloadPathTokenLocked mixes the per-process salt into a generated partial
// path token. The caller holds c.mu; random salt generation failure refuses the
// request instead of falling back to a predictable cross-process name.
func (c *Client) downloadPathTokenLocked(base string) (string, error) {
	if c.downloadPathSalt == "" {
		salt, err := newDownloadPathSalt()
		if err != nil {
			return "", err
		}
		c.downloadPathSalt = salt
	}
	return c.downloadPathSalt + "|" + base, nil
}

// downloadPathSafeLocked reports whether a row may write or publish through
// path. Legacy rows are accepted only for a partial file directly inside the
// configured download directory; a final name or an outside path is refused.
// The caller holds c.mu.
func (c *Client) downloadPathSafeLocked(dl *Download) bool {
	if dl == nil || dl.Path == "" || !acceptTransferName(dl.Name) {
		return false
	}
	dir := c.config.DownloadDir
	if strings.TrimSpace(dir) == "" {
		dir = defaultDownloadDir()
	}
	dir = filepath.Clean(dir)
	if filepath.Dir(dl.Path) != dir || !strings.HasSuffix(filepath.Base(dl.Path), ".part") {
		return false
	}
	final := filepath.Join(dir, filepath.Base(dl.Name))
	return dl.Path != final && filepath.Base(dl.Path) != ".part"
}

// reusablePartialPathLocked reports whether path is the hidden, request-specific
// partial name generated for the configured download directory. Legacy rows
// with arbitrary paths are never trusted as resume handles. The caller holds
// c.mu.
func (c *Client) reusablePartialPathLocked(path, name string) bool {
	if !c.downloadPathSafeLocked(&Download{Name: name, Path: path}) {
		return false
	}
	base := filepath.Base(path)
	if !strings.HasPrefix(base, ".") {
		return false
	}
	stem := strings.TrimSuffix(strings.TrimPrefix(base, "."), ".part")
	dot := strings.LastIndex(stem, ".")
	if dot <= 0 || len(stem[dot+1:]) != 16 || stem[:dot] != filepath.Base(strings.TrimSpace(name)) {
		return false
	}
	_, err := hex.DecodeString(stem[dot+1:])
	return err == nil
}

// downloadGroupPathStartedLocked reports whether this exact logical group
// already owns path. It lets later rows of a batch share a fresh partial file
// without making an unrelated existing file writable.
func (c *Client) downloadGroupPathStartedLocked(group, name, path string) bool {
	if group == "" {
		return false
	}
	for _, dl := range c.downloads {
		if dl != nil && dl.Group == group && dl.Name == name && dl.Path == path {
			return true
		}
	}
	return false
}

// enqueueDownload records one incoming file and starts it when a slot is free.
// offset below zero means resume from the bytes already in the partial file,
// and end zero means read through EOF. A paused row becomes queued again:
// asking for the same file is how the user resumes it. The returned bool is
// false when the waiting list is already full or the peer/name row belongs to
// another community.
func (c *Client) enqueueDownload(peerID, communityID, name string, total, offset, end int64) bool {
	return c.enqueueDownloadHash(peerID, communityID, name, "", total, offset, end)
}

// enqueueDownloadHash records one incoming file selected by name and hash.
func (c *Client) enqueueDownloadHash(peerID, communityID, name, hash string, total, offset, end int64) bool {
	return c.enqueueDownloadGroupHash(peerID, communityID, name, hash, total, offset, end, "")
}

// enqueueDownloadGroup records one incoming range. group is empty for a
// single-source download and shared by all rows of a multi-source download.
func (c *Client) enqueueDownloadGroup(peerID, communityID, name string, total, offset, end int64, group string) bool {
	return c.enqueueDownloadGroupHash(peerID, communityID, name, "", total, offset, end, group)
}

// enqueueDownloadGroupHash records one incoming range for the file selected by hash.
func (c *Client) enqueueDownloadGroupHash(peerID, communityID, name, hash string, total, offset, end int64, group string) bool {
	c.downloadWriteMu.Lock()
	c.mu.Lock()
	accepted, promote := c.enqueueDownloadGroupLocked(peerID, communityID, name, hash, total, offset, end, group)
	c.mu.Unlock()
	c.downloadWriteMu.Unlock()
	if accepted && promote {
		c.promoteDownloads()
	}
	return accepted
}

// enqueueDownloadGroupLocked records one range while c.mu is held. The second
// result asks the caller to promote downloads after releasing the lock; no
// network request is made while the lock is held.
func (c *Client) enqueueDownloadGroupLocked(peerID, communityID, name, hash string, total, offset, end int64, group string) (accepted, promote bool) {
	if peerID == "" || communityID == "" || !acceptTransferName(name) || !acceptDownloadHash(hash) {
		return false, false
	}
	key := downloadMapKey(peerID, name, hash)
	if c.downloads == nil {
		c.downloads = map[string]*Download{}
	}
	trimFinishedTransfers(c.downloads)
	var previous *Download
	if existing := c.downloads[key]; existing != nil {
		previous = existing
		if existing.CommunityID != communityID {
			return false, false
		}
		if group != "" && existing.Group == group && (existing.Status == "done" || existing.Status == "error") {
			// A terminal row already belongs to this logical group. Starting the
			// same group again could alias its old partial path or leave sibling
			// rows behind; a new multi-source request uses a new group id.
			return false, false
		}
		if existing.Group != group && existing.Status != "done" && existing.Status != "error" {
			// A new request must not resume or overwrite another logical
			// multi-source group using the same peer and file name.
			return false, false
		}
		switch existing.Status {
		case "active", "queued":
			return true, false
		case "paused", "interrupted":
			if !c.reusablePartialPathLocked(existing.Path, existing.Name) {
				// A legacy row cannot be resumed through an arbitrary path. Keep
				// its bytes untouched and make it retryable as a fresh request.
				existing.Status = "error"
				existing.RangeDone = false
				resetTransferSpeed(existing)
				return false, false
			}
			if existing.RangeDone {
				// The bytes for this range are already present. Do not issue a
				// zero-length GET; the other group rows can finish the file.
				existing.Status = "active"
				return true, true
			}
			// A repeated offer for the same row resumes its existing partial
			// path and offset. In particular, an interrupted single-source row
			// must not fall through and replace itself with a fresh request.
			existing.Status = "queued"
			existing.QueuedAt = time.Now().UnixNano()
			resetTransferSpeed(existing)
			return true, true
		}
	}
	if countTransfer(c.downloads, "queued")+countTransfer(c.downloads, "active")+countTransfer(c.downloads, "paused")+countTransfer(c.downloads, "interrupted") >= maxQueuedTransfers {
		logFileNote("download queue full, refused "+name, "download queue full")
		return false, false
	}
	part := ""
	reuse := false
	var resumedSize int64
	if previous != nil && group == "" && previous.Group == "" && previous.Status == "error" &&
		previous.Path != "" && previous.Total == total && previous.End == end &&
		!downloadRangeComplete(previous) && (offset < 0 || previous.Offset == offset) && c.reusablePartialPathLocked(previous.Path, previous.Name) {
		// Only a single-source retry of the same unfinished request may reuse
		// its own hidden partial file. Multi-source batches always start with a
		// fresh group path so one row cannot inherit another row's bytes.
		part = previous.Path
		reuse = true
	}
	if reuse {
		info, statErr := files.RegularFileInfo(filepath.Dir(part), filepath.Base(part))
		switch {
		case statErr == nil:
			if info.Size() != previous.Offset {
				// The file was truncated, extended, or replaced outside the row's
				// bookkeeping. Never mix its bytes with a new request.
				reuse = false
				part = ""
			} else {
				resumedSize = info.Size()
			}
		case os.IsNotExist(statErr):
			if previous.Offset != 0 {
				reuse = false
				part = ""
			}
		default:
			// A symlink, hard link, permission error, or replaced parent is not
			// a safe resume source.
			return false, false
		}
	}
	if !reuse {
		base := group
		if base == "" {
			c.downloadPathSeq++
			base = fmt.Sprintf("single-%d", c.downloadPathSeq)
		}
		token, err := c.downloadPathTokenLocked(base)
		if err != nil {
			return false, false
		}
		part = partFileUnique(c.config.DownloadDir, name, token)

		// A fresh path must not already contain a file. Later rows of the same
		// multi-source group are the deliberate exception: they share the path
		// created by the first row of this batch.
		pathStarted := c.downloadGroupPathStartedLocked(group, name, part)
		if group == "" && c.downloadPathInUseLocked(part) {
			return false, false
		}
		if group != "" && c.downloadPathInUseLocked(part) && !pathStarted {
			return false, false
		}
		_, statErr := files.RegularFileInfo(filepath.Dir(part), filepath.Base(part))
		if statErr == nil && !pathStarted {
			return false, false
		}
		if statErr != nil && !os.IsNotExist(statErr) {
			return false, false
		}
	}
	if offset < 0 {
		offset = 0
		if reuse {
			offset = resumedSize
		} else {
			// A fresh request never resumes an arbitrary file that happens to
			// occupy its generated name.
			_, statErr := files.RegularFileInfo(filepath.Dir(part), filepath.Base(part))
			if statErr == nil {
				return false, false
			}
			if !os.IsNotExist(statErr) {
				return false, false
			}
		}
		if offset > total || (end > 0 && offset > end) {
			return false, false
		}
		end = 0
	} else if !reuse && group == "" && offset != 0 {
		// Writing at a nonzero offset into a fresh single-source path could
		// create a sparse file or leave old trailing bytes.
		return false, false
	}
	now := time.Now().UnixNano()
	c.downloads[key] = &Download{
		CommunityID: communityID,
		Name:        name,
		Hash:        hash,
		PeerID:      peerID,
		Offset:      offset,
		Total:       total,
		Status:      "queued",
		Path:        part,
		Started:     time.Now().Unix(),
		End:         end,
		Start:       offset,
		Group:       group,
		QueuedAt:    now,
	}
	return true, true
}

// downloadGroupRow is one source range in an atomic multi-source enqueue.
type downloadGroupRow struct {
	peerID string
	offset int64
	end    int64
}

// enqueueDownloadGroupBatch inserts every source range before promoting any
// of them. If a later row is refused, all rows touched by this batch are
// restored, so no GET can have been sent for a half-created logical download.
// The caller must not hold c.mu.
func (c *Client) enqueueDownloadGroupBatch(communityID, name string, total int64, rows []downloadGroupRow, group string) bool {
	return c.enqueueDownloadGroupBatchHash(communityID, name, "", total, rows, group)
}

// enqueueDownloadGroupBatchHash queues one multi-source file selected by hash.
func (c *Client) enqueueDownloadGroupBatchHash(communityID, name, hash string, total int64, rows []downloadGroupRow, group string) bool {
	if communityID == "" || !acceptTransferName(name) || !acceptDownloadHash(hash) || group == "" || len(rows) == 0 {
		return false
	}
	c.downloadWriteMu.Lock()
	promote := false
	defer func() {
		c.downloadWriteMu.Unlock()
		if promote {
			c.promoteDownloads()
		}
	}()
	c.mu.Lock()
	if c.downloads == nil {
		c.downloads = map[string]*Download{}
	}
	// Snapshot the whole map, not just the requested keys: trimming may remove
	// unrelated history before a later row is refused. Restoration then returns
	// the exact pre-request state, including pointer identity and row values.
	type snapshot struct {
		pointer *Download
		value   Download
	}
	originals := make(map[string]snapshot, len(c.downloads))
	for key, old := range c.downloads {
		if old == nil {
			originals[key] = snapshot{}
			continue
		}
		originals[key] = snapshot{pointer: old, value: *old}
	}
	restore := func() {
		for key := range c.downloads {
			delete(c.downloads, key)
		}
		for key, old := range originals {
			if old.pointer == nil {
				c.downloads[key] = nil
				continue
			}
			*old.pointer = old.value
			c.downloads[key] = old.pointer
		}
	}
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		if row.peerID == "" || row.offset < 0 || row.end <= row.offset || row.end > total ||
			!c.downloadSourceAllowedLocked(row.peerID, communityID, true) {
			c.mu.Unlock()
			return false
		}
		key := downloadMapKey(row.peerID, name, hash)
		if seen[key] {
			c.mu.Unlock()
			return false
		}
		seen[key] = true
		if old := c.downloads[key]; old != nil {
			if old.CommunityID != communityID {
				// Even terminal history cannot be reused by another community.
				c.mu.Unlock()
				return false
			}
			if old.Status != "done" && old.Status != "error" {
				// A batch starts a new logical group; it never merges with an
				// already running or waiting request for the same peer and name.
				c.mu.Unlock()
				return false
			}
		}
	}
	for _, row := range rows {
		accepted, requestPromotion := c.enqueueDownloadGroupLocked(row.peerID, communityID, name, hash, total, row.offset, row.end, group)
		if !accepted {
			// A refused batch must not promote unrelated pre-existing rows after
			// rolling back rows inserted by this request.
			promote = false
			restore()
			c.mu.Unlock()
			return false
		}
		promote = promote || requestPromotion
	}
	for _, row := range rows {
		key := downloadMapKey(row.peerID, name, hash)
		if dl := c.downloads[key]; dl != nil && dl.Group == group {
			dl.GroupSize = len(rows)
		}
	}
	c.mu.Unlock()
	return true
}

// downloadPartPathLocked is downloadPartPath for a caller that already holds c.mu.
func (c *Client) downloadPartPathLocked(name string) string {
	return partFile(c.config.DownloadDir, name)
}

// downloadRequestRemaining returns the still-needed part of one row. A row
// whose received offset already reaches its assigned end needs only its EOF;
// issuing another data GET would either be empty or overlap another range.
func downloadRequestRemaining(dl *Download) (start, length, end int64, ok bool) {
	if dl == nil || dl.Offset < 0 || dl.Total < 0 || dl.Offset > dl.Total || dl.End < 0 || dl.End > dl.Total {
		return 0, 0, 0, false
	}
	start = dl.Offset
	if dl.End > 0 {
		if start >= dl.End {
			return 0, 0, 0, false
		}
		return start, dl.End - start, dl.End, true
	}
	if dl.Total == 0 {
		if start == 0 {
			return 0, 0, 0, true
		}
		return 0, 0, 0, false
	}
	if start >= dl.Total {
		return 0, 0, 0, false
	}
	return start, dl.Total - start, dl.Total, true
}

// promoteDownloads starts queued downloads while fewer than the limit are active.
// Only a direct session owned by the row's own community is eligible. The
// caller must not hold c.mu or downloadWriteMu.
func (c *Client) promoteDownloads() {
	c.downloadWriteMu.Lock()
	c.mu.Lock()
	limit := transferSlots(c.config.MaxDownloads, defaultMaxDownloads)
	active := countTransfer(c.downloads, "active")
	connected := make(map[string]bool, len(c.conns))
	for id, sec := range c.conns {
		communityID := c.linkCommunity[id]
		if sec != nil && !c.relayModeFor(id, communityID) && communityID != "" && c.peerAdmittedLocked(id, communityID) {
			connected[transferConnectionKey(id, communityID)] = true
		}
	}
	start := pickDownloadsToStart(c.downloads, active, limit, connected)
	jobs := make([]downloadJob, 0, len(start))
	for _, dl := range start {
		if dl.CommunityID == "" || dl.RangeDone {
			continue
		}
		if !c.downloadPathSafeLocked(dl) {
			dl.Status = "error"
			dl.RangeDone = false
			resetTransferSpeed(dl)
			continue
		}
		_, length, _, ok := downloadRequestRemaining(dl)
		if !ok {
			// The bytes are present but the EOF was lost. Do not issue a
			// zero-length or overlapping request; make the row retryable.
			dl.Status = "error"
			dl.RangeDone = false
			resetTransferSpeed(dl)
			continue
		}
		dl.Status = "active"
		jobs = append(jobs, downloadJob{peer: dl.PeerID, community: dl.CommunityID, name: dl.Name, offset: dl.Offset, length: length, conn: c.conns[dl.PeerID], row: dl})
	}
	c.mu.Unlock()
	c.downloadWriteMu.Unlock()
	for _, job := range jobs {
		c.sendDownloadGET(job)
	}
}

// downloadJob is one GET that promoteDownloads already marked active.
type downloadJob struct {
	peer      string
	community string
	name      string
	offset    int64
	length    int64
	conn      *session.SecureConn
	row       *Download // exact row generation that authorized this GET
}

// sendDownloadGET asks the peer for the bytes of one active download.
// A failed send marks the row as an error so it does not keep the slot and retry forever.
func (c *Client) sendDownloadGET(job downloadJob) {
	c.mu.Lock()
	dl := c.downloads[downloadMapKey(job.peer, job.name, job.row.Hash)]
	if job.community == "" || dl == nil || dl != job.row || dl.Status != "active" || dl.CommunityID != job.community || dl.Offset != job.offset {
		c.mu.Unlock()
		return
	}
	// Recheck the connection immediately before using the captured session.
	// A replacement or a revoked direct link must not receive this GET.
	if c.conns[job.peer] != job.conn || c.linkCommunity[job.peer] != job.community || !c.peerAdmittedLocked(job.peer, job.community) || c.relayModeFor(job.peer, job.community) {
		c.mu.Unlock()
		c.reconcileStaleDownloadGET(job)
		return
	}
	c.mu.Unlock()
	fail := func(why error) {
		if why != nil {
			logFileNote(fmt.Sprintf("download %s: %v", job.name, why), fmt.Sprintf("Réception de fichier depuis %s: %v", shortID(job.peer), why))
		}
		c.downloadWriteMu.Lock()
		c.mu.Lock()
		if current := c.downloads[downloadMapKey(job.peer, job.name, job.row.Hash)]; current == job.row && current != nil && current.Status == "active" && current.CommunityID == job.community && current.Offset == job.offset {
			current.Status = "error"
			resetTransferSpeed(current)
		}
		c.mu.Unlock()
		c.downloadWriteMu.Unlock()
		c.promoteDownloads()
	}
	if job.conn == nil {
		fail(nil)
		return
	}
	req := files.GetReq{Name: job.name, Hash: job.row.Hash, Offset: job.offset, Length: job.length}
	b, err := files.Encode("GET", req)
	if err != nil {
		fail(err)
		return
	}
	// Rate limiting can sleep, so validate the row and session after the wait.
	// The read lock covers the actual small GET write: a replacement or a new
	// download generation cannot slip between the check and the network write.
	if err := c.applyRateLimit(job.peer, len(b)); err != nil {
		fail(err)
		return
	}
	c.mu.RLock()
	current := c.conns[job.peer] == job.conn && c.linkCommunity[job.peer] == job.community && c.peerAdmittedLocked(job.peer, job.community) && !c.relayModeFor(job.peer, job.community) && c.downloads[downloadMapKey(job.peer, job.name, job.row.Hash)] == job.row && job.row.Status == "active" && job.row.Offset == job.offset
	var writeErr error
	if current {
		writeErr = job.conn.WriteMessage(b)
	}
	c.mu.RUnlock()
	if writeErr != nil {
		fail(writeErr)
		return
	}
	if !current {
		c.reconcileStaleDownloadGET(job)
		return
	}
	// A replacement can happen just after the write lock is released. If the
	// row is still waiting for this GET, park it instead of leaving an active
	// row with no request in flight on either session.
	c.reconcileStaleDownloadGET(job)
	logFileReceive(job.peer, job.name, fmt.Sprintf("at offset %d", job.offset))
}

// reconcileStaleDownloadGET parks an active row when its captured session was
// replaced or revoked before/after a GET write. A newer row, offset, pause, or
// completion owns the transition and is left untouched. The caller must not
// hold c.mu or downloadWriteMu.
func (c *Client) reconcileStaleDownloadGET(job downloadJob) {
	c.downloadWriteMu.Lock()
	c.mu.Lock()
	dl := c.downloads[downloadMapKey(job.peer, job.name, job.row.Hash)]
	connectionCurrent := c.conns[job.peer] == job.conn && c.linkCommunity[job.peer] == job.community && c.peerAdmittedLocked(job.peer, job.community) && !c.relayModeFor(job.peer, job.community)
	if dl == job.row && dl != nil && dl.Status == "active" && dl.CommunityID == job.community && dl.Offset == job.offset && !connectionCurrent {
		dl.Status = "interrupted"
		resetTransferSpeed(dl)
		c.mu.Unlock()
		c.downloadWriteMu.Unlock()
		c.promoteDownloads()
		c.reassignStalled()
		return
	}
	c.mu.Unlock()
	c.downloadWriteMu.Unlock()
}

// uploadShareValidLocked reports whether an exact-mode upload still belongs to
// a currently configured, visible share. Legacy path-only queue rows have no
// root metadata and retain their compatibility behavior; request-driven rows
// always take this check.
// The caller holds c.mu for reading or writing.
func (c *Client) uploadShareValidLocked(up *Download) bool {
	if up == nil {
		return false
	}
	if up.LocalRoot == "" {
		return true
	}
	if up.CommunityID == "" || up.LocalPath == "" || up.LocalName == "" || !filepath.IsAbs(up.LocalPath) {
		return false
	}
	root := filepath.Clean(up.LocalRoot)
	path := filepath.Clean(up.LocalPath)
	if root == "" || path != filepath.Join(root, up.LocalName) {
		return false
	}
	for _, sd := range c.sharedDirsForIndexLocked() {
		if !sameDir(sd.Path, root) {
			continue
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || rel != up.LocalName || rel == "." || rel == ".." || filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			continue
		}
		if sd.Community != "" {
			resolved, ok := canonicalCommunityScope(c.config.Communities, sd.Community)
			if !ok || resolved != up.CommunityID {
				continue
			}
		} else if _, ok := c.communityByID(up.CommunityID); !ok {
			continue
		}
		return true
	}
	return false
}

// revokeInvalidUploadsLocked stops queued and active exact-mode uploads whose
// share, community scope, or root disappeared. Active sends notice the status
// change at their next frame check; no new GET can revive the row.
// The caller holds c.mu for writing.
func (c *Client) revokeInvalidUploadsLocked() {
	for _, up := range c.uploads {
		if up == nil || up.LocalRoot == "" || up.Status == "done" || up.Status == "error" {
			continue
		}
		if !c.uploadShareValidLocked(up) {
			up.Status = "error"
			resetTransferSpeed(up)
		}
	}
}

// errUploadGenerationChanged reports that a newer GET or a revoked session
// retired the upload while its frame was being prepared.
var errUploadGenerationChanged = errors.New("upload generation changed")

// writeUploadFrame applies rate limiting before taking the client read lock,
// then checks the exact upload generation and captured session while writing.
// Holding that read lock across the network write prevents a replacement GET
// from installing a new row between the check and the frame emission.
func (c *Client) writeUploadFrame(peerID, communityID, name string, gen int64, sec *session.SecureConn, frame []byte) error {
	if err := c.applyRateLimit(peerID, len(frame)); err != nil {
		return err
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	up := c.uploads[peerID+"|"+name]
	if sec == nil || up == nil || up.Status != "active" || up.CommunityID != communityID || up.Gen != gen || !c.uploadShareValidLocked(up) || c.directConnForCommunityLocked(peerID, communityID) != sec {
		return errUploadGenerationChanged
	}
	return sec.WriteMessage(frame)
}

// runUpload sends one file that admitUpload or promoteUploads already marked
// active. It retains the compatibility entry point for older callers; new
// request paths use runUploadForGenerationAndSession with the exact row/session.
func (c *Client) runUpload(peerID, communityID, name string) {
	key := peerID + "|" + name
	c.mu.RLock()
	up := c.uploads[key]
	var gen int64
	if up != nil {
		gen = up.Gen
	}
	c.mu.RUnlock()
	c.runUploadForGenerationAndSession(peerID, communityID, name, gen, nil)
}

// runUploadForGenerationAndSession sends only the row generation and direct
// session that authorized this goroutine. A newer GET or a replaced connection
// makes the goroutine exit without touching the replacement row.
func (c *Client) runUploadForGenerationAndSession(peerID, communityID, name string, gen int64, expected *session.SecureConn) {
	defer c.promoteUploads()
	key := peerID + "|" + name
	c.mu.Lock()
	up := c.uploads[key]
	if communityID == "" || up == nil || up.Status != "active" || up.CommunityID != communityID || up.Gen != gen {
		c.mu.Unlock()
		return
	}
	currentSec := c.directConnForCommunityLocked(peerID, communityID)
	if expected != nil && currentSec != expected {
		c.mu.Unlock()
		return
	}
	sec := currentSec
	if sec == nil {
		up.Status = "error"
		resetTransferSpeed(up)
		c.mu.Unlock()
		return
	}
	if !c.uploadShareValidLocked(up) {
		up.Status = "error"
		resetTransferSpeed(up)
		c.mu.Unlock()
		return
	}
	path, root, rel, offset, length, total, mtime, hash := up.LocalPath, up.LocalRoot, up.LocalName, up.Offset, up.Length, up.Total, up.LocalMtime, up.LocalHash
	c.mu.Unlock()
	logFileSend(peerID, name)
	var rc io.ReadCloser
	var err error
	if root != "" {
		// A request-driven share upload must always be pinned to the indexed
		// metadata and content. A negative timestamp or missing hash is an
		// invalid exact-mode row, never permission to use the compatibility open.
		if mtime < 0 || len(hash) != sha256.Size*2 {
			c.noteUpload(peerID, communityID, name, offset, total, "error", 0, gen)
			return
		}
		// A newer GET replaces this row and increments Gen. Stop an obsolete
		// whole-file verification as soon as that happens, and also when the
		// direct session has been replaced, so repeated requests cannot leave
		// several full-file hashes running for the same upload slot.
		canceled := func() bool {
			if !c.uploadStillActive(peerID, communityID, name, gen) {
				return true
			}
			c.mu.RLock()
			current := c.directConnForCommunityLocked(peerID, communityID)
			c.mu.RUnlock()
			return current != sec
		}
		rc, _, err = files.OpenRangeWithinExactWithCancel(root, rel, offset, length, total, mtime, hash, canceled)
	} else {
		// The legacy entry point is retained for queue tests and older callers.
		// Request handlers supply a non-empty root and therefore cannot reach it.
		// OpenRange still rejects every symlink component.
		rc, _, err = files.OpenRange(path, offset, length)
	}
	if err != nil {
		c.noteUpload(peerID, communityID, name, offset, total, "error", 0, gen)
		return
	}
	defer rc.Close()
	c.noteUpload(peerID, communityID, name, offset, total, "active", 0, gen)
	buf := make([]byte, 512*1024)
	for {
		if !c.uploadStillActive(peerID, communityID, name, gen) {
			return
		}
		n, err := rc.Read(buf)
		if n > 0 {
			frame := files.EncodeBinaryData(name, offset, buf[:n], false)
			if err := c.writeUploadFrame(peerID, communityID, name, gen, sec, frame); err != nil {
				c.noteUpload(peerID, communityID, name, offset, total, "error", 0, gen)
				return
			}
			offset += int64(n)
			c.noteUpload(peerID, communityID, name, offset, total, "active", n, gen)
		}
		if err != nil {
			if err != io.EOF {
				// A local read failure is not a successful end of file. Do not
				// send the normal EOF frame: the receiver must not finalize a
				// truncated partial download. The row is failed so it can be retried.
				c.noteUpload(peerID, communityID, name, offset, total, "error", 0, gen)
				return
			}
			frame := files.EncodeBinaryData(name, offset, nil, true)
			status := "done"
			if err := c.writeUploadFrame(peerID, communityID, name, gen, sec, frame); err != nil {
				status = "error"
			}
			c.noteUpload(peerID, communityID, name, offset, total, status, 0, gen)
			return
		}
	}
}

// uploadStillActive reports whether this outgoing file still owns a slot.
// A dropped connection or a newer GET must stop the send so the slot is freed.
func (c *Client) uploadStillActive(peerID, communityID, name string, gen int64) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	up := c.uploads[peerID+"|"+name]
	return communityID != "" && up != nil && up.Status == "active" && up.CommunityID == communityID && up.Gen == gen && c.uploadShareValidLocked(up)
}

// writeDownloadChunk writes one received block at offset below the download
// directory. The files package pins the root and rejects symlink or hard-link
// replacement; the caller checks that the download is still active afterwards.
func writeDownloadChunk(path string, offset int64, data []byte) error {
	return files.WriteRangeWithin(filepath.Dir(path), filepath.Base(path), offset, data)
}

// ensureEmptyDownloadFile materializes the partial path of an empty download.
// A zero-length peer response has no chunk to create it, so the final rename
// would otherwise fail. An existing partial file is accepted only when it is
// already an empty regular file; a nonempty or unsafe path is left untouched.
func ensureEmptyDownloadFile(path string) error {
	root, name := filepath.Dir(path), filepath.Base(path)
	info, err := files.RegularFileInfo(root, name)
	if err == nil {
		if info.Size() != 0 {
			return errors.New("nonempty partial file for an empty download")
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	return files.WriteRangeWithin(root, name, 0, nil)
}

// freeDownloadName chooses the local name of a finished download.
// The remote basename is kept when it is free. A second file with the same
// basename and another hash gets a short hash suffix, then a counter, so the
// earlier file is not replaced. At most 256 names are tried.
func freeDownloadName(dir, base, hash string) string {
	if base == "" || base == "." || base == ".." {
		base = "fichier"
	}
	if _, err := os.Lstat(filepath.Join(dir, base)); os.IsNotExist(err) {
		return base
	}
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	short := hash
	if len(short) > 8 {
		short = short[:8]
	}
	if short == "" {
		short = "copy"
	}
	candidate := stem + "-" + short + ext
	if _, err := os.Lstat(filepath.Join(dir, candidate)); os.IsNotExist(err) {
		return candidate
	}
	for i := 2; i <= 256; i++ {
		candidate = fmt.Sprintf("%s-%s-%d%s", stem, short, i, ext)
		if _, err := os.Lstat(filepath.Join(dir, candidate)); os.IsNotExist(err) {
			return candidate
		}
	}
	return candidate
}

// acceptDownloadHash keeps an empty hash, used by an older request, or a
// SHA-256 digest in hexadecimal. Any other value is refused before it can
// select a file or become part of a download key.
func acceptDownloadHash(hash string) bool {
	if hash == "" {
		return true
	}
	if len(hash) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(hash)
	return err == nil
}

// downloadMapKey identifies one download row. An empty hash keeps the older
// peer|name key, so a request that does not name the bytes still finds its row.
func downloadMapKey(peerID, name, hash string) string {
	if hash == "" {
		return peerID + "|" + name
	}
	return peerID + "|" + name + "|" + hash
}

// downloadKeyForFrameLocked finds the download that a data frame belongs to.
// Frames carry the name and not the hash, so only one download of that peer
// and name may be active. The caller holds c.mu.
func (c *Client) downloadKeyForFrameLocked(peerID, name string) string {
	var found string
	matches := 0
	for key, dl := range c.downloads {
		if dl == nil || dl.PeerID != peerID || dl.Name != name {
			continue
		}
		if dl.Status == "active" && !dl.RangeDone {
			return key
		}
		found = key
		matches++
	}
	if matches == 1 {
		return found
	}
	return peerID + "|" + name
}

// downloadControlKeyLocked finds the row a pause, resume, or delete names.
// A hash selects one row. Without a hash, the peer and name must identify
// one unfinished row. The caller holds c.mu.
func (c *Client) downloadControlKeyLocked(peerID, name, hash string) string {
	if hash != "" {
		return downloadMapKey(peerID, name, hash)
	}
	var found string
	matches := 0
	for key, dl := range c.downloads {
		if dl == nil || dl.PeerID != peerID || dl.Name != name || dl.Status == "done" {
			continue
		}
		found = key
		matches++
	}
	if matches == 1 {
		return found
	}
	if _, ok := c.downloads[peerID+"|"+name]; ok {
		return peerID + "|" + name
	}
	return ""
}

// downloadNameBusyLocked reports whether this peer already has an active
// download of name. Binary frames identify chunks by name, so a second hash
// of the same name waits until the first send finishes. The caller holds c.mu.
func downloadNameBusyLocked(items map[string]*Download, peerID, name string, except *Download) bool {
	for _, dl := range items {
		if dl == nil || dl == except || dl.PeerID != peerID || dl.Name != name {
			continue
		}
		if dl.Status == "active" && !dl.RangeDone {
			return true
		}
	}
	return false
}

// acceptTransferName keeps a modest, canonical relative file name for a local
// transfer command. Index entries use canonical relative names, so rejecting
// absolute paths, dot components, and non-canonical spellings does not discard
// a valid shared file. It also prevents a remote name from making final
// publication derive a path outside the download directory.
func acceptTransferName(name string) bool {
	if name == "" || len(name) > 512 || filepath.IsAbs(name) || filepath.VolumeName(name) != "" {
		return false
	}
	clean := filepath.Clean(name)
	if clean == "." || clean == ".." || clean != name || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return false
	}
	for _, r := range name {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}

// uploadBytesPerSecond is the shared cap on bytes handed to a peer connection.
// A settings value of at least 1 is mebibytes per second. Above the settings
// ceiling it is cut, so a hand-edited file cannot ask for a rate the limiter
// cannot build. Zero and negative mean that cap is off. A positive
// rate_limit_global from the configuration file is then used as bytes per second.
func uploadBytesPerSecond(cfg Config) int64 {
	mbps := cfg.UploadMBps
	if mbps > maxUploadMBps {
		mbps = maxUploadMBps
	}
	if mbps >= 1 {
		return int64(mbps) << 20
	}
	if cfg.RateLimitGlobal > 0 {
		return cfg.RateLimitGlobal
	}
	return 0
}

// limiterBurst is the token-bucket burst for a byte rate: one second of that
// rate, kept inside a 32-bit int so every build can construct the limiter.
// WaitN refuses a frame larger than this burst.
func limiterBurst(bps int64) int {
	if bps > int64(math.MaxInt32) {
		return math.MaxInt32
	}
	if bps < 1 {
		return 1
	}
	return int(bps)
}

// storedUploadMBps checks an upload cap before it is saved.
// -1 and 0 mean unlimited and are stored as 0. Any other number below
// 1 MiB/s is refused, as is a fraction or a number above maxUploadMBps.
// The bool is false when the value must not be saved.
func storedUploadMBps(configured float64) (int, bool) {
	if math.IsNaN(configured) || math.IsInf(configured, 0) {
		return 0, false
	}
	if configured == 0 || configured == -1 {
		return 0, true
	}
	if configured < 1 || configured > maxUploadMBps || configured != math.Trunc(configured) {
		return 0, false
	}
	return int(configured), true
}

// storedTransferSlots keeps a settings value. Zero means "use the default".
// Values above maxTransferSlots are cut. The running limit is transferSlots.
func storedTransferSlots(configured int) int {
	if configured <= 0 {
		return 0
	}
	if configured > maxTransferSlots {
		return maxTransferSlots
	}
	return configured
}

// handleDownloadControl pauses, resumes, or deletes one incoming transfer.
// Uploads are not controlled here: only downloads are pausable and removable.
func (c *Client) handleDownloadControl(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Action string `json:"action"`
		Peer   string `json:"peer"`
		Name   string `json:"name"`
		Hash   string `json:"hash"`
	}
	if err := decodeJSON(r, 4096, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !validHexID(req.Peer) || !acceptTransferName(req.Name) || !acceptDownloadHash(req.Hash) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	var ok bool
	switch req.Action {
	case "pause":
		ok = c.pauseDownloadHash(req.Peer, req.Name, req.Hash)
	case "resume":
		ok = c.resumeDownloadHash(req.Peer, req.Name, req.Hash)
	case "delete":
		ok = c.deleteDownloadHash(req.Peer, req.Name, req.Hash)
	default:
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// pauseDownload stops one active or queued download and lets the next queued file start.
// The partial file is kept. A paused row does not occupy a slot.
func (c *Client) pauseDownload(peerID, name string) (ok bool) {
	return c.pauseDownloadHash(peerID, name, "")
}

// pauseDownloadHash pauses the download selected by name and hash.
func (c *Client) pauseDownloadHash(peerID, name, hash string) (ok bool) {
	c.downloadWriteMu.Lock()
	promote := false
	defer func() {
		c.downloadWriteMu.Unlock()
		if promote {
			c.promoteDownloads()
		}
	}()
	c.mu.Lock()
	key := c.downloadControlKeyLocked(peerID, name, hash)
	dl := c.downloads[key]
	if dl == nil {
		c.mu.Unlock()
		return false
	}
	paused := false
	for _, row := range c.downloads {
		if row == nil {
			continue
		}
		if dl.Group == "" {
			if row != dl {
				continue
			}
		} else if row.Group != dl.Group {
			continue
		}
		if row.Status != "active" && row.Status != "queued" {
			continue
		}
		row.Status = "paused"
		resetTransferSpeed(row)
		paused = true
	}
	c.mu.Unlock()
	if !paused {
		return false
	}
	promote = true
	return true
}

// resumeDownload puts a paused download back on the queue, at the tail,
// and starts it when a slot and the peer are free.
func (c *Client) resumeDownload(peerID, name string) (ok bool) {
	return c.resumeDownloadHash(peerID, name, "")
}

// resumeDownloadHash resumes the download selected by name and hash.
func (c *Client) resumeDownloadHash(peerID, name, hash string) (ok bool) {
	c.downloadWriteMu.Lock()
	promote := false
	defer func() {
		c.downloadWriteMu.Unlock()
		if promote {
			c.promoteDownloads()
		}
	}()
	c.mu.Lock()
	key := c.downloadControlKeyLocked(peerID, name, hash)
	dl := c.downloads[key]
	if dl == nil {
		c.mu.Unlock()
		return false
	}
	resumed := false
	now := time.Now().UnixNano()
	for _, row := range c.downloads {
		if row == nil {
			continue
		}
		if dl.Group == "" {
			if row != dl {
				continue
			}
		} else if row.Group != dl.Group {
			continue
		}
		if row.Status != "paused" {
			continue
		}
		if !c.reusablePartialPathLocked(row.Path, row.Name) {
			row.Status = "error"
			row.RangeDone = false
			resetTransferSpeed(row)
			continue
		}
		if row.RangeDone {
			// Do not request an already delivered range again. The other rows
			// still own the completion of the logical file.
			row.Status = "active"
			resumed = true
			continue
		}
		row.Status = "queued"
		row.QueuedAt = now
		resetTransferSpeed(row)
		resumed = true
	}
	c.mu.Unlock()
	if !resumed {
		return false
	}
	promote = true
	return true
}

// retireCommunityDownloadsLocked removes every row owned by communityID and
// returns only safe partial paths that can be removed after unlocking. The
// caller holds downloadWriteMu and c.mu, so no new request can reuse a path.
func (c *Client) retireCommunityDownloadsLocked(communityID string) []string {
	removed := make(map[string]*Download)
	for key, dl := range c.downloads {
		if dl != nil && dl.CommunityID == communityID {
			removed[key] = dl
		}
	}
	for key := range removed {
		delete(c.downloads, key)
	}
	paths := make(map[string]bool)
	for _, dl := range removed {
		if c.downloadPathSafeLocked(dl) && !c.downloadPathInUseLocked(dl.Path) {
			paths[dl.Path] = true
		}
	}
	out := make([]string, 0, len(paths))
	for path := range paths {
		out = append(out, path)
	}
	return out
}

// deleteDownload drops an active, queued, or paused download and its partial file.
// A finished file in the download folder is left in place. Deleting one row of a
// multi-source group cancels the whole logical file, so no source is left writing
// to a partial path after the user asked to remove it.
func (c *Client) deleteDownload(peerID, name string) (ok bool) {
	return c.deleteDownloadHash(peerID, name, "")
}

// deleteDownloadHash deletes the download selected by name and hash.
func (c *Client) deleteDownloadHash(peerID, name, hash string) (ok bool) {
	c.downloadWriteMu.Lock()
	promote := false
	defer func() {
		c.downloadWriteMu.Unlock()
		if promote {
			c.promoteDownloads()
		}
	}()
	c.mu.Lock()
	key := c.downloadControlKeyLocked(peerID, name, hash)
	dl := c.downloads[key]
	if dl == nil || dl.Status == "done" {
		c.mu.Unlock()
		return false
	}
	if dl.Group != "" {
		// A group is one logical file. Refuse ambiguous identity instead of
		// deleting only a subset and leaving siblings able to write.
		for _, other := range c.downloads {
			if other == nil || other.Group != dl.Group {
				continue
			}
			if other.Name != dl.Name || other.CommunityID != dl.CommunityID || other.Total != dl.Total || other.GroupSize != dl.GroupSize {
				c.mu.Unlock()
				return false
			}
		}
	}
	removed := make(map[string]*Download)
	if dl.Group == "" {
		removed[key] = dl
		delete(c.downloads, key)
	} else {
		for otherKey, other := range c.downloads {
			if other != nil && other.Group == dl.Group {
				removed[otherKey] = other
				delete(c.downloads, otherKey)
			}
		}
	}
	// Legacy groups can contain different partial paths. Remove every safe
	// partial only after the whole group is gone, never an arbitrary row path.
	remove := make(map[string]bool)
	for _, row := range removed {
		if c.downloadPathSafeLocked(row) && !c.downloadPathInUseLocked(row.Path) {
			remove[row.Path] = true
		}
	}
	c.mu.Unlock()
	for path := range remove {
		_ = os.Remove(path)
	}
	promote = true
	return true
}

// admitUpload queues or starts one outgoing file using the legacy path-only
// entry point. New request handlers should use admitUploadAt with a share root.
// It returns true when this caller should send the bytes now.
func (c *Client) admitUpload(peerID, communityID, name, path string, offset, length, total int64) bool {
	return c.admitUploadAt(peerID, communityID, name, "", "", path, offset, length, total)
}

// admitUploadAt queues or starts one outgoing file and retains the exact share
// root and relative name for the later no-follow open. The metadata-pinned
// variant is used by request handlers that have just validated a cache row.
func (c *Client) admitUploadAt(peerID, communityID, name, root, rel, path string, offset, length, total int64) bool {
	return c.admitUploadAtMetadata(peerID, communityID, name, root, rel, path, offset, length, total, -1, "")
}

// admitUploadAtMetadata queues one send with the expected modification time
// and content hash. A validated request pins the descriptor and hash so a path
// replacement cannot change the bytes sent; share-rooted rows without a valid
// stamp are refused by runUpload rather than taking a compatibility open. A later GET
// for the same file replaces the send at the new offset and retires the old one.
// A peer/name row already owned by another community is never replaced.
func (c *Client) admitUploadAtMetadata(peerID, communityID, name, root, rel, path string, offset, length, total, mtime int64, hash string) bool {
	ok, _ := c.admitUploadAtMetadataForSession(peerID, communityID, name, root, rel, path, offset, length, total, mtime, hash, nil)
	return ok
}

// admitUploadAtMetadataForSession admits an upload and returns the exact row
// generation. When expected is non-nil, the direct session check and row creation
// share c.mu, so a replaced connection cannot authorize a stale GET.
func (c *Client) admitUploadAtMetadataForSession(peerID, communityID, name, root, rel, path string, offset, length, total, mtime int64, hash string, expected *session.SecureConn) (bool, int64) {
	if peerID == "" || communityID == "" || name == "" {
		return false, 0
	}
	if root != "" && (mtime < 0 || len(hash) != sha256.Size*2) {
		// A share-rooted request must carry a complete exact stamp. Reject it
		// before creating a row instead of falling back to a weaker open.
		return false, 0
	}
	key := peerID + "|" + name
	c.mu.Lock()
	defer c.mu.Unlock()
	if expected != nil && c.directConnForCommunityLocked(peerID, communityID) != expected {
		return false, 0
	}
	if c.uploads == nil {
		c.uploads = map[string]*Download{}
	}
	trimFinishedTransfers(c.uploads)
	c.revokeInvalidUploadsLocked()
	existing := c.uploads[key]
	if existing != nil && existing.CommunityID != communityID {
		return false, 0
	}
	if existing != nil && existing.LocalHash != "" && hash != "" && existing.LocalHash != hash && (existing.Status == "active" || existing.Status == "queued") {
		// Frames carry the name, not the hash. Replacing this send would
		// deliver the other file's bytes to the download already in flight.
		return false, 0
	}
	gen := int64(1)
	fresh := existing == nil || (existing.Status != "active" && existing.Status != "queued")
	if existing != nil {
		gen = existing.Gen + 1
	}
	active := countTransfer(c.uploads, "active")
	waiting := countTransfer(c.uploads, "queued")
	if fresh && active+waiting >= maxQueuedTransfers {
		logFileNote("upload queue full, refused "+name, "upload queue full")
		return false, 0
	}
	up := &Download{
		CommunityID: communityID,
		Name:        name,
		PeerID:      peerID,
		Offset:      offset,
		Total:       total,
		Length:      length,
		LocalPath:   path,
		LocalRoot:   root,
		LocalName:   rel,
		LocalMtime:  mtime,
		LocalHash:   hash,
		Started:     time.Now().Unix(),
		QueuedAt:    time.Now().UnixNano(),
		Status:      "queued",
		Gen:         gen,
	}
	if !c.uploadShareValidLocked(up) {
		return false, 0
	}
	c.uploads[key] = up
	active = countTransfer(c.uploads, "active")
	if active >= transferSlots(c.config.MaxUploads, defaultMaxUploads) || c.conns[peerID] == nil || c.linkCommunity[peerID] != communityID || !c.peerAdmittedLocked(peerID, communityID) || c.relayModeFor(peerID, communityID) {
		return false, 0
	}
	up.Status = "active"
	return true, up.Gen
}

// promoteUploads starts the oldest queued uploads that fit under the limit.
// A peer that is no longer connected is skipped so the files behind it still go out.
// The caller must not hold c.mu.
func (c *Client) promoteUploads() {
	c.mu.Lock()
	c.revokeInvalidUploadsLocked()
	limit := transferSlots(c.config.MaxUploads, defaultMaxUploads)
	active := countTransfer(c.uploads, "active")
	connected := make(map[string]bool, len(c.conns))
	for id, sec := range c.conns {
		communityID := c.linkCommunity[id]
		if sec != nil && !c.relayModeFor(id, communityID) && communityID != "" && c.peerAdmittedLocked(id, communityID) {
			connected[transferConnectionKey(id, communityID)] = true
		}
	}
	start := pickDownloadsToStart(c.uploads, active, limit, connected)
	type uploadStart struct {
		peer      string
		community string
		name      string
		gen       int64
		sec       *session.SecureConn
	}
	var starts []uploadStart
	for _, up := range start {
		if up.CommunityID == "" {
			continue
		}
		up.Status = "active"
		starts = append(starts, uploadStart{
			peer: up.PeerID, community: up.CommunityID, name: up.Name, gen: up.Gen,
			sec: c.directConnForCommunityLocked(up.PeerID, up.CommunityID),
		})
	}
	c.mu.Unlock()
	for _, start := range starts {
		go c.runUploadForGenerationAndSession(start.peer, start.community, start.name, start.gen, start.sec)
	}
}
