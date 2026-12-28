package main

import (
	"testing"
	"time"
)

// TestIndexPostWaitSpacesMultipleCommunitiesAndRetries checks the pure pacing
// calculation without sleeping or starting HTTP requests.
func TestIndexPostWaitSpacesMultipleCommunitiesAndRetries(t *testing.T) {
	previousGap := indexPostGap
	indexPostGap = 31 * time.Second
	t.Cleanup(func() {
		indexPostGap = previousGap
	})

	now := time.Now()
	last := now.Add(-10 * time.Second)
	communityLast := now.Add(-20 * time.Second)
	multi := indexPushJob{comms: []CommunityConfig{{ID: "one"}, {ID: "two"}}}
	if got := indexPostWait(multi, last, communityLast, now); got != 42*time.Second {
		t.Fatalf("multi-community wait = %s, want 42s", got)
	}

	single := indexPushJob{comms: []CommunityConfig{{ID: "one"}}}
	if got := indexPostWait(single, last, communityLast, now); got != 0 {
		t.Fatalf("ordinary single-community send was delayed: %s", got)
	}
	retry := single
	retry.attempts = 1
	if got := indexPostWait(retry, last, communityLast, now); got != 42*time.Second {
		t.Fatalf("retry wait = %s, want 42s", got)
	}

	old := now.Add(-2 * time.Hour)
	if got := indexPostWait(multi, old, old, now); got != 0 {
		t.Fatalf("expired schedule still waits: %s", got)
	}
}
