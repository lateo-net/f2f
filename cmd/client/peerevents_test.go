package main

import (
	"testing"

	clientapi "f2f/internal/client"
)

// TestUpdatePeerEventCursorHandlesResetAndBackwardsSequence checks that reset
// pages and a server sequence moving backwards both refresh and move the cursor.
func TestUpdatePeerEventCursorHandlesResetAndBackwardsSequence(t *testing.T) {
	tests := []struct {
		name      string
		since     int64
		pageSeq   int64
		pageReset bool
		wantSeq   int64
		wantReset bool
	}{
		{name: "normal page", since: 3, pageSeq: 5, wantSeq: 5, wantReset: false},
		{name: "reset page", since: 10, pageSeq: 2, pageReset: true, wantSeq: 2, wantReset: true},
		{name: "backwards page", since: 10, pageSeq: 2, wantSeq: 2, wantReset: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			since := map[string]int64{"cid": tc.since}
			gotReset := updatePeerEventCursor(since, "cid", clientapi.PeerEventPage{
				Seq:   tc.pageSeq,
				Reset: tc.pageReset,
			})
			if since["cid"] != tc.wantSeq || gotReset != tc.wantReset {
				t.Fatalf("cursor=%d reset=%v, want cursor=%d reset=%v", since["cid"], gotReset, tc.wantSeq, tc.wantReset)
			}
		})
	}
}
