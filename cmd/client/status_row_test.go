package main

import (
	"strings"
	"testing"
)

// TestStatusRowSharesTheTopLine checks that connection, indexing, and the
// community list sit in one row, in that order, and that a narrow window wraps.
func TestStatusRowSharesTheTopLine(t *testing.T) {
	start := strings.Index(homePage, `<div class="status-row">`)
	if start < 0 {
		t.Fatal("status row missing")
	}
	// The first closing div after the row start is inside the row (the community cell).
	end := strings.Index(homePage[start:], `</div>`)
	row := homePage[start : start+end]
	banner := strings.Index(row, `id="banner"`)
	index := strings.Index(row, `id="index-status"`)
	ctx := strings.Index(row, `id="ctx-bar"`)
	if banner < 0 || index < banner || ctx < index {
		t.Fatalf("row order: %s", row)
	}
	if strings.Contains(row, `id="index-memory"`) {
		t.Fatal("index memory warning should stay on its own line")
	}
	if strings.Contains(row, `id="exposure"`) || strings.Contains(homePage, `<p id="exposure"`) {
		t.Fatal("exposure warnings should not stay on a banner line")
	}
	if !strings.Contains(homePage, `id="exposure-open"`) || !strings.Contains(homePage, `id="exposure-box"`) || !strings.Contains(homePage, "function paintExposure") {
		t.Fatal("exposure warnings should open from the top bar")
	}
	if !strings.Contains(homePage, `min-width: min(100%, 14rem)`) || !strings.Contains(homePage, `text-overflow: ellipsis`) {
		t.Fatal("narrow windows should wrap, and long text should ellipsize")
	}
	if !strings.Contains(homePage, `align-items: center; gap: .5rem`) || !strings.Contains(homePage, `height: 2.6rem`) {
		t.Fatal("status cells should keep one height when the community menu appears")
	}
	if !strings.Contains(homePage, "strong.dataset.tip = label") || !strings.Contains(homePage, "textEl.dataset.tip = text") {
		t.Fatal("truncated status text should stay available on hover")
	}
	if strings.Contains(homePage, "T.server_ok +") || strings.Contains(homePage, "T.server_down +") {
		t.Fatal("the connection label should not append the server URL")
	}
}

// TestBackupRequestPathIsNotARestorableInput checks that the example path on the
// backup request row is plain text. A disabled input can keep a value the browser
// restored, which would hide the local path.
func TestBackupRequestPathIsNotARestorableInput(t *testing.T) {
	start := strings.Index(homePage, `data-t="request_backup"`)
	if start < 0 {
		t.Fatal("backup request button missing")
	}
	form := homePage[max(0, start-400):start]
	if strings.Contains(form, `data-ph="backup_path"`) || strings.Contains(form, "github.com") {
		t.Fatalf("backup path should not be a restorable input: %s", form)
	}
	if !strings.Contains(form, `class="fake-field" data-t="backup_path"`) {
		t.Fatalf("backup path example missing: %s", form)
	}
}

// TestTabsSitCloseToThePanel checks the tab row does not keep a tall gap,
// that a hidden notice between the tabs and the panel takes no space, and
// that the banner has a close button on the right.
func TestTabsSitCloseToThePanel(t *testing.T) {
	if !strings.Contains(homePage, `nav.tabs { display: flex; flex-wrap: wrap; gap: .4rem; margin-bottom: .35rem; }`) {
		t.Fatal("tab row should sit close to the panel")
	}
	if strings.Contains(homePage, `#notice { min-height: 1.2rem`) {
		t.Fatal("an empty notice should not reserve a line")
	}
	if !strings.Contains(homePage, `id="notice" hidden`) {
		t.Fatal("empty notice should collapse")
	}
	if !strings.Contains(homePage, `background: #fff7ed;`) || !strings.Contains(homePage, `color: #7c2d12 !important;`) {
		t.Fatal("a warning notice should be a readable banner")
	}
	if !strings.Contains(homePage, `function notice(text, kind)`) || !strings.Contains(homePage, `kind === 'warn' ? 'alert' : 'status'`) {
		t.Fatal("notice should mark a warning as an alert")
	}
	if !strings.Contains(homePage, `id="notice-close"`) || !strings.Contains(homePage, `data-tip-key="notice_close"`) {
		t.Fatal("the notice banner should have a close button")
	}
	if !strings.Contains(homePage, `el.hidden = true`) || !strings.Contains(homePage, `addEventListener('click', closeNotice)`) {
		t.Fatal("the close button should hide the notice banner")
	}
	if !strings.Contains(homePage, `var noticeHold = 5000;`) || !strings.Contains(homePage, `if (kind === 'ok') noticeTimer = setTimeout(closeNotice, noticeHold);`) {
		t.Fatal("a confirmation should hide itself after a few seconds")
	}
	if !strings.Contains(homePage, `clearTimeout(noticeTimer)`) {
		t.Fatal("a new notice should cancel the confirmation timer")
	}
	nav := strings.Index(homePage, `<nav class="tabs"`)
	panel := strings.Index(homePage, `id="panel-settings"`)
	if nav < 0 || panel < nav || !strings.Contains(homePage[nav:panel], `id="notice"`) || !strings.Contains(homePage[nav:panel], `id="notice-close"`) {
		t.Fatal("notice should stay between the tabs and the first panel")
	}
}
