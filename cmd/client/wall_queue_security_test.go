package main

import "testing"

// newWallQueueTestClient builds a joined wall with a full operation queue.
// The fixture keeps the visible message and its report separate so a test can
// detect any local mutation when enqueueing the operation fails.
func newWallQueueTestClient(t *testing.T) (*Client, string) {
	t.Helper()
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const cid = "community-queue"
	c.config.Communities = []CommunityConfig{{ID: cid, Name: "community"}}
	c.wall = map[string][]ChatMsg{
		cid: {{From: "bbbbbbbbbbbbbbbb", Text: "message", TS: 1, Rec: "record"}},
	}
	c.wallReports = map[string][]wallReport{
		cid: {{Peer: "cccccccccccccccc", TS: 1, Text: "message"}},
	}
	c.wallQueue = map[string][]wallJob{cid: make([]wallJob, wallQueueCap)}
	c.wallRev = map[string]uint64{cid: 7}
	return c, cid
}

// TestWallQueueFullRefusesReportWithoutLocalMutation verifies that a report
// which cannot be queued is not shown as sent until a later successful sync.
func TestWallQueueFullRefusesReportWithoutLocalMutation(t *testing.T) {
	c, cid := newWallQueueTestClient(t)
	if err := c.reportWallMessage(cid, 1); err == nil {
		t.Fatal("a full queue should refuse the report")
	}
	m := c.wall[cid][0]
	if m.Reported || m.Reports != 0 {
		t.Fatalf("report changed local message: %+v", m)
	}
	if c.wallRev[cid] != 7 {
		t.Fatalf("report changed wall revision: %d", c.wallRev[cid])
	}
}

// TestWallQueueFullRefusesDeleteWithoutLocalMutation verifies that a delete
// which cannot be queued leaves both the message and its reports visible.
func TestWallQueueFullRefusesDeleteWithoutLocalMutation(t *testing.T) {
	c, cid := newWallQueueTestClient(t)
	c.wall[cid][0].From = c.identity.ID
	if err := c.deleteWallMessage(cid, 1); err == nil {
		t.Fatal("a full queue should refuse the delete")
	}
	if len(c.wall[cid]) != 1 || c.wall[cid][0].Rec != "record" {
		t.Fatalf("delete changed local message: %+v", c.wall[cid])
	}
	if len(c.wallReports[cid]) != 1 {
		t.Fatalf("delete removed local reports: %+v", c.wallReports[cid])
	}
	if c.wallRev[cid] != 7 {
		t.Fatalf("delete changed wall revision: %d", c.wallRev[cid])
	}
}
