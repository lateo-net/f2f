package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"f2f/internal/session"
	"golang.org/x/time/rate"
)

// TestTransferSlotsDefaultsAndClamp checks the empty setting and the ceiling.
func TestTransferSlotsDefaultsAndClamp(t *testing.T) {
	if transferSlots(0, defaultMaxDownloads) != defaultMaxDownloads {
		t.Fatalf("downloads default")
	}
	if transferSlots(-3, defaultMaxUploads) != defaultMaxUploads {
		t.Fatalf("uploads default")
	}
	if transferSlots(1, defaultMaxDownloads) != 1 {
		t.Fatalf("one slot")
	}
	if transferSlots(maxTransferSlots, defaultMaxDownloads) != maxTransferSlots {
		t.Fatalf("ceiling")
	}
	if transferSlots(maxTransferSlots+8, defaultMaxDownloads) != maxTransferSlots {
		t.Fatalf("above ceiling")
	}
	if storedTransferSlots(0) != 0 || storedTransferSlots(40) != maxTransferSlots {
		t.Fatalf("stored")
	}
}

// TestPickContinuesPastAPauseAndAnOfflineFile is the queue rule:
// a paused download and a queued file whose peer is away do not hold the next file.
func TestPickContinuesPastAPauseAndAnOfflineFile(t *testing.T) {
	items := map[string]*Download{
		"paused":  {Name: "paused", PeerID: "peerpeer", Status: "paused", QueuedAt: 1},
		"offline": {Name: "offline", PeerID: "awayaway", Status: "queued", QueuedAt: 2},
		"next":    {Name: "next", PeerID: "peerpeer", Status: "queued", QueuedAt: 3},
		"later":   {Name: "later", PeerID: "peerpeer", Status: "queued", QueuedAt: 4},
		"running": {Name: "running", PeerID: "peerpeer", Status: "active", QueuedAt: 0},
	}
	got := pickDownloadsToStart(items, 1, 2, map[string]bool{"peerpeer": true})
	if len(got) != 1 || got[0].Name != "next" {
		t.Fatalf("got %s", downloadNames(got))
	}
}

// TestPickDownloadsKeepsFIFO when only one slot is free.
func TestPickDownloadsKeepsFIFO(t *testing.T) {
	items := map[string]*Download{
		"later":  {Name: "later", PeerID: "peerpeer", Status: "queued", QueuedAt: 20},
		"sooner": {Name: "sooner", PeerID: "peerpeer", Status: "queued", QueuedAt: 10},
	}
	got := pickDownloadsToStart(items, 0, 1, map[string]bool{"peerpeer": true})
	if len(got) != 1 || got[0].Name != "sooner" {
		t.Fatalf("got %s", downloadNames(got))
	}
}

// TestPauseFreesTheSlot keeps the paused row out of the active count
// and still offers the file that was waiting behind it.
func TestPauseFreesTheSlot(t *testing.T) {
	peer := "abcdef01"
	c := &Client{
		downloads: map[string]*Download{
			peer + "|one": {Name: "one", PeerID: peer, Status: "active", QueuedAt: 1},
			peer + "|two": {Name: "two", PeerID: peer, Status: "queued", QueuedAt: 2},
		},
		conns: map[string]*session.SecureConn{},
	}
	if !c.pauseDownload(peer, "one") {
		t.Fatal("pause")
	}
	if c.downloads[peer+"|one"].Status != "paused" {
		t.Fatalf("status %s", c.downloads[peer+"|one"].Status)
	}
	if countTransfer(c.downloads, "active") != 0 {
		t.Fatal("paused still counted")
	}
	got := pickDownloadsToStart(c.downloads, 0, defaultMaxDownloads, map[string]bool{peer: true})
	if len(got) != 1 || got[0].Name != "two" {
		t.Fatalf("got %s", downloadNames(got))
	}
}

// TestPauseDownloadPausesWholeGroup checks that pausing one source of a
// multi-source file pauses every source of that file.
func TestPauseDownloadPausesWholeGroup(t *testing.T) {
	c := &Client{
		downloads: map[string]*Download{
			"peer-a|film.iso": {Name: "film.iso", PeerID: "peer-a", Status: "active", Group: "multi-1", GroupSize: 2},
			"peer-b|film.iso": {Name: "film.iso", PeerID: "peer-b", Status: "queued", Group: "multi-1", GroupSize: 2},
			"peer-a|solo.txt": {Name: "solo.txt", PeerID: "peer-a", Status: "active"},
		},
		conns: map[string]*session.SecureConn{},
	}
	if !c.pauseDownload("peer-a", "film.iso") {
		t.Fatal("pause")
	}
	if c.downloads["peer-a|film.iso"].Status != "paused" || c.downloads["peer-b|film.iso"].Status != "paused" {
		t.Fatalf("group status = %s %s", c.downloads["peer-a|film.iso"].Status, c.downloads["peer-b|film.iso"].Status)
	}
	if c.downloads["peer-a|solo.txt"].Status != "active" {
		t.Fatal("pause reached another file")
	}
}

// TestResumeGoesToTheTail puts a paused download behind files already waiting.
func TestResumeGoesToTheTail(t *testing.T) {
	peer := "abcdef01"
	dir := t.TempDir()
	c := &Client{
		config: Config{DownloadDir: dir},
		downloads: map[string]*Download{
			peer + "|old":  {Name: "old", PeerID: peer, Status: "queued", QueuedAt: 5},
			peer + "|held": {Name: "held", PeerID: peer, Status: "paused", QueuedAt: 1, Path: partFileUnique(dir, "held", "resume-test")},
		},
		conns: map[string]*session.SecureConn{},
	}
	if !c.resumeDownload(peer, "held") {
		t.Fatal("resume")
	}
	held := c.downloads[peer+"|held"]
	if held.Status != "queued" || held.QueuedAt <= c.downloads[peer+"|old"].QueuedAt {
		t.Fatalf("tail status %s at %d", held.Status, held.QueuedAt)
	}
}

// TestEnqueueStopsAtTheCap refuses one more waiting download past the bound.
func TestEnqueueStopsAtTheCap(t *testing.T) {
	peer := "abcdef01"
	c := &Client{
		config:    Config{DownloadDir: t.TempDir()},
		downloads: map[string]*Download{},
		conns:     map[string]*session.SecureConn{},
	}
	for i := 0; i < maxQueuedTransfers; i++ {
		if !c.enqueueDownload(peer, "community", fmt.Sprintf("f%d", i), 10, 0, 0) {
			t.Fatalf("enqueue %d", i)
		}
	}
	if c.enqueueDownload(peer, "community", "overflow", 10, 0, 0) {
		t.Fatal("cap")
	}
}

// TestAdmitUploadQueuesPastTwoActive leaves the third file waiting.
func TestAdmitUploadQueuesPastTwoActive(t *testing.T) {
	peer := "abcdef01"
	c := &Client{
		uploads: map[string]*Download{},
		conns:   map[string]*session.SecureConn{},
	}
	for i := 0; i < defaultMaxUploads; i++ {
		name := fmt.Sprintf("busy%d", i)
		c.uploads[peer+"|"+name] = &Download{CommunityID: "community", Name: name, PeerID: peer, Status: "active"}
	}
	if c.admitUpload(peer, "community", "next", "next", 0, 0, 4) {
		t.Fatal("should wait")
	}
	if c.uploads[peer+"|next"] == nil || c.uploads[peer+"|next"].Status != "queued" {
		t.Fatal("queued")
	}
	before := c.uploads[peer+"|busy0"].Gen
	if c.admitUpload(peer, "community", "busy0", "again", 80, 0, 4) {
		t.Fatal("no connection, the restarted send waits")
	}
	got := c.uploads[peer+"|busy0"]
	if got == nil || got.Offset != 80 || got.Gen <= before || got.Status != "queued" {
		t.Fatalf("restart %+v", got)
	}
}

// TestDeleteDownloadRemovesThePartial drops the partial file and keeps a finished one.
func TestDeleteDownloadRemovesThePartial(t *testing.T) {
	dir := t.TempDir()
	part := filepath.Join(dir, "song.mp3.part")
	if err := os.WriteFile(part, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	peer := "abcdef01"
	c := &Client{
		config: Config{DownloadDir: dir},
		downloads: map[string]*Download{
			peer + "|song.mp3": {Name: "song.mp3", PeerID: peer, Status: "queued", Path: part},
		},
		conns: map[string]*session.SecureConn{},
	}
	if !c.deleteDownload(peer, "song.mp3") {
		t.Fatal("delete")
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatalf("partial file: %v", err)
	}
	finished := filepath.Join(dir, "done.mp3")
	if err := os.WriteFile(finished, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	c.downloads[peer+"|done.mp3"] = &Download{Name: "done.mp3", PeerID: peer, Status: "done", Path: finished}
	if c.deleteDownload(peer, "done.mp3") {
		t.Fatal("finished file must stay")
	}
	if _, err := os.Stat(finished); err != nil {
		t.Fatal(err)
	}
}

// TestTransferControlsAreInThePage checks the settings and the pause control exist.
func TestTransferControlsAreInThePage(t *testing.T) {
	for _, needle := range []string{
		`id="max-downloads"`,
		`id="max-uploads"`,
		`id="upload-mbps"`,
		`upload_mbps`,
		`function paintNumber`,
		`dataset.hold`,
		`gen !== stateGen`,
		`data-transfer`,
		`/download-control`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing %s", needle)
		}
	}
	use := strings.Index(homePage, `id="dl-use"`)
	instant := strings.Index(homePage, `id="max-downloads"`)
	if use < 0 || instant < 0 || use > instant {
		t.Fatal("the folder button should stay above the options that save immediately")
	}
	if strings.Contains(homePage, `id="form-transfer-limits"`) {
		t.Fatal("transfer limits should save on change, without their own submit button")
	}
	if !strings.Contains(homePage, `data-t="upload_mbps"></span> <button type="button" class="info" data-tip-key="upload_mbps_help">i</button> <input id="upload-mbps"`) {
		t.Fatal("upload help should sit beside the label, before the number")
	}
	if !strings.Contains(homePage, `data-t="download_title"></span> <button type="button" class="info" data-tip-key="download_help">`) {
		t.Fatal("the downloads title should keep the generic zone tip")
	}
	if !strings.Contains(homePage, `data-t="download_current"></span> <button type="button" class="info" data-tip-key="download_folder_help">`) {
		t.Fatal("the folder rules should sit beside the folder name")
	}
	if strings.Contains(homePage, `id="max-mb"`) || strings.Contains(homePage, `max_file_mb`) {
		t.Fatal("the file-size cap should be gone")
	}
	if !strings.Contains(homePage, `d.speed > 0 ? ' · ' + fmtBytes(d.speed) + '/s' : ''`) {
		t.Fatal("the transfer row should hide a speed that is not measured yet")
	}
}

// TestLanguageAndOutboxSaveOnChange checks that language and pending-message
// persistence post as soon as they change and no longer have their own save button.
func TestLanguageAndOutboxSaveOnChange(t *testing.T) {
	for _, gone := range []string{`id="form-lang"`, `id="form-max"`, `id="form-chat-outbox"`, `id="max-mb"`, `commitMaxFile`} {
		if strings.Contains(homePage, gone) {
			t.Fatalf("save form still present: %s", gone)
		}
	}
	for _, needle := range []string{
		`id="lang"`,
		`getElementById('lang').addEventListener('change'`,
		`/set-language`,
		`id="persist-chat-outbox"`,
		`persist_chat_outbox: want`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing %s", needle)
		}
	}
}

// TestAppearanceSavesOnChange checks that picking an appearance posts at once.
// The archive upload keeps its own button.
func TestAppearanceSavesOnChange(t *testing.T) {
	if strings.Contains(homePage, `id="form-template"`) || strings.Contains(homePage, `data-t="apply"`) {
		t.Fatal("the appearance list should save on change, without an apply button")
	}
	for _, needle := range []string{
		`id="template-id"`,
		`id="template-history"`,
		`id="template-report"`,
		`id="template-remove"`,
		`remove.hidden = !(uploaded && state && state.theme_moderator && !!templateReported[id])`,
		`data-t="template_history"`,
		`el.hidden = id === 'light' || id === 'dark' || !id`,
		`function refreshTemplateHistory`,
		`if (templatesLoading)`,
		`templatesLoading = true`,
		`return id + ' ' + when + ' ' + op`,
		`getElementById('template-id').addEventListener('change'`,
		`/set-template`,
		`id="form-archive"`,
		`form.reset()`,
		`sel.dataset.hold === '1'`,
		`seenTemplateStamp !== next.template_stamp`,
		`location.reload()`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing %s", needle)
		}
	}
}

// TestStoredUploadMBpsRefusesACapBelowOne checks the unlimited sentinels
// and the floor of 1 MiB/s. A fraction cannot sneak under that floor.
func TestStoredUploadMBpsRefusesACapBelowOne(t *testing.T) {
	for _, v := range []float64{0, -1} {
		got, ok := storedUploadMBps(v)
		if !ok || got != 0 {
			t.Fatalf("%v -> %d ok=%v", v, got, ok)
		}
	}
	if got, ok := storedUploadMBps(1); !ok || got != 1 {
		t.Fatalf("one mebibyte %d ok=%v", got, ok)
	}
	if got, ok := storedUploadMBps(float64(maxUploadMBps)); !ok || got != maxUploadMBps {
		t.Fatalf("ceiling %d ok=%v", got, ok)
	}
	for _, v := range []float64{0.5, -2, 0.9, 1.5, float64(maxUploadMBps + 1), math.NaN(), math.Inf(1)} {
		if _, ok := storedUploadMBps(v); ok {
			t.Fatalf("accepted %v", v)
		}
	}
}

// TestUploadBytesPerSecond checks that a settings cap is mebibytes and that
// an unlimited setting still honors a byte cap from the configuration file.
func TestUploadBytesPerSecond(t *testing.T) {
	if uploadBytesPerSecond(Config{}) != 0 || uploadBytesPerSecond(Config{UploadMBps: -1}) != 0 {
		t.Fatal("unlimited")
	}
	if uploadBytesPerSecond(Config{UploadMBps: 2}) != 2<<20 {
		t.Fatal("two mebibytes")
	}
	if uploadBytesPerSecond(Config{UploadMBps: maxUploadMBps + 50}) != int64(maxUploadMBps)<<20 {
		t.Fatal("clamped")
	}
	if uploadBytesPerSecond(Config{RateLimitGlobal: 8000}) != 8000 {
		t.Fatal("file cap")
	}
	// The settings cap replaces a leftover byte cap. A value under 1 MiB/s
	// would make the burst smaller than one 512 KiB chunk, and the send would
	// not wait.
	if uploadBytesPerSecond(Config{UploadMBps: 1, RateLimitGlobal: 1000}) != 1<<20 {
		t.Fatal("settings cap wins")
	}
}

// TestApplyRateLimitUsesTheUploadCap checks that the shared limiter follows
// the settings and disappears when the cap is turned off.
func TestApplyRateLimitUsesTheUploadCap(t *testing.T) {
	c := &Client{config: Config{UploadMBps: 1}}
	c.applyRateLimit("peer", 1)
	if c.rateGlobal == nil || c.rateGlobalBps != 1<<20 || c.rateGlobal.Limit() != rate.Limit(1<<20) {
		t.Fatalf("bps %d", c.rateGlobalBps)
	}
	c.config.UploadMBps = 0
	c.applyRateLimit("peer", 1)
	if c.rateGlobal != nil || c.rateGlobalBps != 0 {
		t.Fatal("unlimited")
	}
}

// TestTransferSpeedWaitsForATwoSecondWindow checks that speed is the bytes
// moved over at least two seconds, not one 512 KiB block divided by one second.
func TestTransferSpeedWaitsForATwoSecondWindow(t *testing.T) {
	var dl Download
	dl.Status = "active"
	t0 := time.Date(2026, 12, 19, 1, 0, 0, 0, time.UTC)
	chunk := int64(512 * 1024)
	if noteTransferSpeed(&dl, 0, chunk, t0) || dl.Speed != 0 {
		t.Fatal("the first block only opens the window")
	}
	off := chunk
	for i := 1; i <= 6; i++ {
		start := off
		off += chunk
		if noteTransferSpeed(&dl, start, off, t0.Add(time.Duration(i)*200*time.Millisecond)) {
			t.Fatal("a block inside the window must not publish a speed")
		}
	}
	if dl.Speed != 0 {
		t.Fatalf("speed inside the window: %d", dl.Speed)
	}
	start := off
	off += chunk
	if !noteTransferSpeed(&dl, start, off, t0.Add(2*time.Second)) {
		t.Fatal("the closed window should publish a speed")
	}
	want := off / 2
	if dl.Speed != want {
		t.Fatalf("speed %d want %d", dl.Speed, want)
	}
	shown := transferForUI(&dl, t0.Add(2*time.Second+speedWindow+time.Millisecond))
	if shown.Speed != 0 {
		t.Fatalf("a silent transfer should hide the old speed, got %d", shown.Speed)
	}
	if dl.Speed != want {
		t.Fatal("the stored speed stays until the next window")
	}
}

// TestDownloadSpeedIgnoresABurstOfChunks checks that several 512 KiB blocks
// received at once leave the speed unpublished until the window closes.
func TestDownloadSpeedIgnoresABurstOfChunks(t *testing.T) {
	dir := t.TempDir()
	peer := "abcdef01"
	name := "big.iso"
	c := &Client{
		config:     Config{DownloadDir: dir, Communities: []CommunityConfig{{ID: "community"}}},
		downloads:  map[string]*Download{},
		peerScores: map[string]int64{},
		peers:      map[string][]PeerView{"community": {{PeerID: peer}}},
	}
	c.downloads[peer+"|"+name] = &Download{
		CommunityID: "community", Name: name, PeerID: peer, Status: "active", Path: partFile(dir, name), Total: 8 << 20,
	}
	chunk := make([]byte, 512*1024)
	var off int64
	for i := 0; i < 8; i++ {
		c.handleBinaryData(peer, "community", name, off, chunk, false)
		off += int64(len(chunk))
	}
	dl := c.downloads[peer+"|"+name]
	if dl.Offset != off {
		t.Fatalf("offset %d want %d", dl.Offset, off)
	}
	if dl.Speed != 0 {
		t.Fatalf("burst speed %d, want unpublished", dl.Speed)
	}
}

// downloadNames renders picked rows for a failure message.
func downloadNames(items []*Download) string {
	names := make([]string, 0, len(items))
	for _, dl := range items {
		if dl != nil {
			names = append(names, dl.Name)
		}
	}
	return strings.Join(names, ",")
}
