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
