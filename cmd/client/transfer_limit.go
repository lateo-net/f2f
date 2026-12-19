package main

import (
	"encoding/json"
	"io"
	"log"
	"math"
	"net/http"
	"os"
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
// Paused and queued rows stay: the user can still resume or delete them.
func trimFinishedTransfers(items map[string]*Download) {
	if len(items) <= maxQueuedTransfers {
		return
	}
	for key, dl := range items {
		if dl == nil || dl.Status == "done" || dl.Status == "error" {
			delete(items, key)
		}
	}
}

// countTransfer reports how many rows have status.
func countTransfer(items map[string]*Download, status string) int {
	n := 0
	for _, dl := range items {
		if dl != nil && dl.Status == status {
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
		if dl == nil || dl.Status != "queued" {
			continue
		}
		if !connected[dl.PeerID] {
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
	if len(queued) > free {
		queued = queued[:free]
	}
	return queued
}

// enqueueDownload records one incoming file and starts it when a slot is free.
// offset below zero means resume from the bytes already in the partial file,
// and end zero means read through EOF. A paused row becomes queued again:
// asking for the same file is how the user resumes it. The returned bool is
// false when the waiting list is already full.
func (c *Client) enqueueDownload(peerID, name string, total, offset, end int64) bool {
	if peerID == "" || name == "" {
		return false
	}
	key := peerID + "|" + name
	c.mu.Lock()
	if c.downloads == nil {
		c.downloads = map[string]*Download{}
	}
	trimFinishedTransfers(c.downloads)
	if existing := c.downloads[key]; existing != nil {
		switch existing.Status {
		case "active", "queued":
			c.mu.Unlock()
			return true
		case "paused":
			existing.Status = "queued"
			existing.QueuedAt = time.Now().UnixNano()
			resetTransferSpeed(existing)
			c.mu.Unlock()
			c.promoteDownloads()
			return true
		}
	}
	if countTransfer(c.downloads, "queued")+countTransfer(c.downloads, "active")+countTransfer(c.downloads, "paused") >= maxQueuedTransfers {
		c.mu.Unlock()
		log.Printf("download queue full, refused %s", name)
		return false
	}
	part := c.downloadPartPathLocked(name)
	if offset < 0 {
		offset = 0
		if info, err := os.Stat(part); err == nil {
			offset = info.Size()
		}
		end = 0
	}
	now := time.Now().UnixNano()
	c.downloads[key] = &Download{
		Name:     name,
		PeerID:   peerID,
		Offset:   offset,
		Total:    total,
		Status:   "queued",
		Path:     part,
		Started:  time.Now().Unix(),
		End:      end,
		QueuedAt: now,
	}
	c.mu.Unlock()
	c.promoteDownloads()
	return true
}

// downloadPartPathLocked is downloadPartPath for a caller that already holds c.mu.
func (c *Client) downloadPartPathLocked(name string) string {
	return partFile(c.config.DownloadDir, name)
}

// promoteDownloads starts queued downloads while fewer than the limit are active.
// The caller must not hold c.mu.
func (c *Client) promoteDownloads() {
	c.mu.Lock()
	limit := transferSlots(c.config.MaxDownloads, defaultMaxDownloads)
	active := countTransfer(c.downloads, "active")
	connected := make(map[string]bool, len(c.conns))
	for id, sec := range c.conns {
		if sec != nil && !c.relayMode[id] {
			connected[id] = true
		}
	}
	start := pickDownloadsToStart(c.downloads, active, limit, connected)
	jobs := make([]downloadJob, 0, len(start))
	for _, dl := range start {
		dl.Status = "active"
		length := int64(0)
		if dl.End > dl.Offset {
			length = dl.End - dl.Offset
		}
		jobs = append(jobs, downloadJob{peer: dl.PeerID, name: dl.Name, offset: dl.Offset, length: length, conn: c.conns[dl.PeerID]})
	}
	c.mu.Unlock()
	for _, job := range jobs {
		c.sendDownloadGET(job)
	}
}

// downloadJob is one GET that promoteDownloads already marked active.
type downloadJob struct {
	peer   string
	name   string
	offset int64
	length int64
	conn   *session.SecureConn
}

// sendDownloadGET asks the peer for the bytes of one active download.
// A failed send marks the row as an error so it does not keep the slot and retry forever.
func (c *Client) sendDownloadGET(job downloadJob) {
	c.mu.Lock()
	dl := c.downloads[job.peer+"|"+job.name]
	if dl == nil || dl.Status != "active" {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	fail := func(why error) {
		if why != nil {
			log.Printf("download %s: %v", job.name, why)
		}
		c.mu.Lock()
		if dl := c.downloads[job.peer+"|"+job.name]; dl != nil && dl.Status == "active" {
			dl.Status = "error"
			resetTransferSpeed(dl)
		}
		c.mu.Unlock()
		c.promoteDownloads()
	}
	if job.conn == nil {
		fail(nil)
		return
	}
	req := files.GetReq{Name: job.name, Offset: job.offset, Length: job.length}
	b, err := files.Encode("GET", req)
	if err != nil {
		fail(err)
		return
	}
	if err := c.writeLimited(job.peer, job.conn, b); err != nil {
		fail(err)
		return
	}
	log.Printf("download %s from %s at offset %d", job.name, shortID(job.peer), job.offset)
}

// runUpload sends one file that admitUpload or promoteUploads already marked active.
// It always looks for the next queued upload when it finishes, including on error.
func (c *Client) runUpload(peerID, name string) {
	defer c.promoteUploads()
	key := peerID + "|" + name
	c.mu.Lock()
	up := c.uploads[key]
	if up == nil || up.Status != "active" {
		c.mu.Unlock()
		return
	}
	path, offset, length, total, gen := up.LocalPath, up.Offset, up.Length, up.Total, up.Gen
	c.mu.Unlock()
	rc, _, err := files.OpenRange(path, offset, length)
	if err != nil {
		c.noteUpload(peerID, name, offset, total, "error", 0, gen)
		return
	}
	defer rc.Close()
	c.noteUpload(peerID, name, offset, total, "active", 0, gen)
	buf := make([]byte, 512*1024)
	for {
		if !c.uploadStillActive(peerID, name, gen) {
			return
		}
		n, err := rc.Read(buf)
		if n > 0 {
			frame := files.EncodeBinaryData(name, offset, buf[:n], false)
			c.mu.RLock()
			sec, ok := c.conns[peerID]
			c.mu.RUnlock()
			if !ok || c.writeLimited(peerID, sec, frame) != nil {
				c.noteUpload(peerID, name, offset, total, "error", 0, gen)
				return
			}
			offset += int64(n)
			c.noteUpload(peerID, name, offset, total, "active", n, gen)
		}
		if err != nil {
			status := "done"
			if err != io.EOF {
				status = "error"
			}
			frame := files.EncodeBinaryData(name, offset, nil, true)
			c.mu.RLock()
			sec, ok := c.conns[peerID]
			c.mu.RUnlock()
			if !ok || sec.WriteMessage(frame) != nil {
				status = "error"
			}
			c.noteUpload(peerID, name, offset, total, status, 0, gen)
			return
		}
	}
}

// uploadStillActive reports whether this outgoing file still owns a slot.
// A dropped connection or a newer GET must stop the send so the slot is freed.
func (c *Client) uploadStillActive(peerID, name string, gen int64) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	up := c.uploads[peerID+"|"+name]
	return up != nil && up.Status == "active" && up.Gen == gen
}

// writeDownloadChunk writes one received block at offset.
// The caller checks that the download is still active before and after.
func writeDownloadChunk(path string, offset int64, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return err
		}
	}
	_, err = f.Write(data)
	return err
}

// acceptTransferName keeps a modest file name for a local transfer command.
// A control character or a huge name is refused.
func acceptTransferName(name string) bool {
	if name == "" || len(name) > 512 {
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
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !validHexID(req.Peer) || !acceptTransferName(req.Name) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	var ok bool
	switch req.Action {
	case "pause":
		ok = c.pauseDownload(req.Peer, req.Name)
	case "resume":
		ok = c.resumeDownload(req.Peer, req.Name)
	case "delete":
		ok = c.deleteDownload(req.Peer, req.Name)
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
func (c *Client) pauseDownload(peerID, name string) bool {
	key := peerID + "|" + name
	c.mu.Lock()
	dl := c.downloads[key]
	if dl == nil || (dl.Status != "active" && dl.Status != "queued") {
		c.mu.Unlock()
		return false
	}
	dl.Status = "paused"
	resetTransferSpeed(dl)
	c.mu.Unlock()
	c.promoteDownloads()
	return true
}

// resumeDownload puts a paused download back on the queue, at the tail,
// and starts it when a slot and the peer are free.
func (c *Client) resumeDownload(peerID, name string) bool {
	key := peerID + "|" + name
	c.mu.Lock()
	dl := c.downloads[key]
	if dl == nil || dl.Status != "paused" {
		c.mu.Unlock()
		return false
	}
	dl.Status = "queued"
	dl.QueuedAt = time.Now().UnixNano()
	c.mu.Unlock()
	c.promoteDownloads()
	return true
}

// deleteDownload drops an active, queued, or paused download and its partial file.
// A finished file in the download folder is left in place. The next queued file starts.
func (c *Client) deleteDownload(peerID, name string) bool {
	key := peerID + "|" + name
	c.mu.Lock()
	dl := c.downloads[key]
	if dl == nil || dl.Status == "done" {
		c.mu.Unlock()
		return false
	}
	path := dl.Path
	delete(c.downloads, key)
	c.mu.Unlock()
	if strings.HasSuffix(path, ".part") {
		os.Remove(path)
	}
	c.promoteDownloads()
	return true
}

// admitUpload queues or starts one outgoing file.
// It returns true when this caller should send the bytes now.
// A later GET for a file already active or queued replaces that send at the new
// offset. The previous runUpload stops because its generation no longer matches,
// so a paused download can resume without a second sender and without a hole.
func (c *Client) admitUpload(peerID, name, path string, offset, length, total int64) bool {
	key := peerID + "|" + name
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.uploads == nil {
		c.uploads = map[string]*Download{}
	}
	trimFinishedTransfers(c.uploads)
	existing := c.uploads[key]
	gen := int64(1)
	fresh := existing == nil || (existing.Status != "active" && existing.Status != "queued")
	if existing != nil {
		gen = existing.Gen + 1
	}
	active := countTransfer(c.uploads, "active")
	waiting := countTransfer(c.uploads, "queued")
	if fresh && active+waiting >= maxQueuedTransfers {
		log.Printf("upload queue full, refused %s", name)
		return false
	}
	up := &Download{
		Name:      name,
		PeerID:    peerID,
		Offset:    offset,
		Total:     total,
		Length:    length,
		LocalPath: path,
		Started:   time.Now().Unix(),
		QueuedAt:  time.Now().UnixNano(),
		Status:    "queued",
		Gen:       gen,
	}
	c.uploads[key] = up
	active = countTransfer(c.uploads, "active")
	if active >= transferSlots(c.config.MaxUploads, defaultMaxUploads) || c.conns[peerID] == nil {
		return false
	}
	up.Status = "active"
	return true
}

// promoteUploads starts the oldest queued uploads that fit under the limit.
// A peer that is no longer connected is skipped so the files behind it still go out.
// The caller must not hold c.mu.
func (c *Client) promoteUploads() {
	c.mu.Lock()
	limit := transferSlots(c.config.MaxUploads, defaultMaxUploads)
	active := countTransfer(c.uploads, "active")
	connected := make(map[string]bool, len(c.conns))
	for id, sec := range c.conns {
		if sec != nil {
			connected[id] = true
		}
	}
	start := pickDownloadsToStart(c.uploads, active, limit, connected)
	var names []string
	for _, up := range start {
		up.Status = "active"
		names = append(names, up.PeerID+"|"+up.Name)
	}
	c.mu.Unlock()
	for _, key := range names {
		peer, name, _ := strings.Cut(key, "|")
		go c.runUpload(peer, name)
	}
}
