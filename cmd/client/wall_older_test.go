package main

import (
	"strings"
	"testing"
)

// TestWallWindowShowsOlderOnlyWhenAPageRemains checks the button's condition.
// Fifty messages or fewer fill the screen. The next page is offered only past that.
func TestWallWindowShowsOlderOnlyWhenAPageRemains(t *testing.T) {
	all := make([]ChatMsg, 50)
	for i := range all {
		all[i].Text = "m"
	}
	got, more := wallWindow(all, nil, 0)
	if more || len(got) != 50 {
		t.Fatalf("full page: %d more=%v", len(got), more)
	}
	all = append(all, ChatMsg{Text: "extra"})
	got, more = wallWindow(all, nil, 0)
	if !more || len(got) != 50 || got[0].Text != "m" || got[len(got)-1].Text != "extra" {
		t.Fatalf("one past the page: %d more=%v first=%q", len(got), more, got[0].Text)
	}
	got, more = wallWindow(all, got, len(got))
	if more || len(got) != 51 {
		t.Fatalf("after one older load: %d more=%v", len(got), more)
	}
	long := make([]ChatMsg, 120)
	for i := range long {
		long[i].TS = int64(i)
	}
	page, more := wallWindow(long, nil, 0)
	if !more || len(page) != 50 || page[0].TS != 70 {
		t.Fatalf("first page of 120: len=%d ts=%d more=%v", len(page), page[0].TS, more)
	}
	page, more = wallWindow(long, page, len(page))
	if !more || len(page) != 100 || page[0].TS != 20 {
		t.Fatalf("second page: len=%d ts=%d more=%v", len(page), page[0].TS, more)
	}
	page, more = wallWindow(long, page, 0)
	if !more || len(page) != 100 || page[0].TS != 20 {
		t.Fatalf("refresh keeps the loaded run: len=%d ts=%d more=%v", len(page), page[0].TS, more)
	}
	page, more = wallWindow(long, page, len(page))
	if more || len(page) != 120 || page[0].TS != 0 {
		t.Fatalf("everything loaded: len=%d more=%v", len(page), more)
	}
	if !strings.Contains(homePage, `id="wall-older" data-t="older" hidden`) || !strings.Contains(homePage, "state.wall_older[cid]") {
		t.Fatal("the older button should stay hidden until the state says messages remain")
	}
}
