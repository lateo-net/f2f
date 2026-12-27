package main

import (
	"strings"
	"testing"
)

// TestWallWindowShowsOlderOnlyWhenAPageRemains checks the button's condition.
// A full page fills the initial view. The next page is offered only past that.
func TestWallWindowShowsOlderOnlyWhenAPageRemains(t *testing.T) {
	all := make([]ChatMsg, wallPageSize)
	for i := range all {
		all[i].Text = "m"
	}
	got, more := wallWindow(all, nil, 0)
	if more || len(got) != wallPageSize {
		t.Fatalf("full page: %d more=%v", len(got), more)
	}
	all = append(all, ChatMsg{Text: "extra"})
	got, more = wallWindow(all, nil, 0)
	if !more || len(got) != wallPageSize || got[0].Text != "m" || got[len(got)-1].Text != "extra" {
		t.Fatalf("one past the page: %d more=%v first=%q", len(got), more, got[0].Text)
	}
	got, more = wallWindow(all, got, len(got))
	if more || len(got) != wallPageSize+1 {
		t.Fatalf("after one older load: %d more=%v", len(got), more)
	}
	long := make([]ChatMsg, 3*wallPageSize)
	for i := range long {
		long[i].TS = int64(i)
	}
	page, more := wallWindow(long, nil, 0)
	if !more || len(page) != wallPageSize || page[0].TS != int64(len(long)-wallPageSize) {
		t.Fatalf("first page of 120: len=%d ts=%d more=%v", len(page), page[0].TS, more)
	}
	page, more = wallWindow(long, page, len(page))
	if !more || len(page) != 2*wallPageSize || page[0].TS != int64(len(long)-2*wallPageSize) {
		t.Fatalf("second page: len=%d ts=%d more=%v", len(page), page[0].TS, more)
	}
	page, more = wallWindow(long, page, 0)
	if !more || len(page) != 2*wallPageSize || page[0].TS != int64(len(long)-2*wallPageSize) {
		t.Fatalf("refresh keeps the loaded run: len=%d ts=%d more=%v", len(page), page[0].TS, more)
	}
	page, more = wallWindow(long, page, len(page))
	if more || len(page) != len(long) || page[0].TS != 0 {
		t.Fatalf("everything loaded: len=%d more=%v", len(page), more)
	}
	if !strings.Contains(homePage, `id="wall-older" data-t="older" hidden`) || !strings.Contains(homePage, "state.wall_older[cid]") {
		t.Fatal("the older button should stay hidden until the state says messages remain")
	}
}
