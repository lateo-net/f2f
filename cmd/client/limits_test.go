package main

import "testing"

// TestNoteServerLimitsKeepsDefaultsWhenAbsent checks that an older /v1/info
// without size fields leaves the client on its previous download caps.
func TestNoteServerLimitsKeepsDefaultsWhenAbsent(t *testing.T) {
	c := &Client{}
	c.noteServerLimits(serverSizeInfo{})
	if c.indexDownloadLimit() != clientIndexBodyDefault {
		t.Fatalf("index download %d", c.indexDownloadLimit())
	}
	plan := c.wallFetchPlan()
	if plan.pages != clientWallPagesDefault || plan.pageBytes != clientWallPageDefault {
		t.Fatalf("wall plan %+v", plan)
	}
	if c.publishedIndexLimit() != 0 || c.publishedWallRecordLimit() != 0 {
		t.Fatal("unpublished limits were stored")
	}
}

// TestNoteServerLimitsFollowsThePublishedCaps checks that a current server
// sizes the wall download and that an oversized blob is known before the post.
func TestNoteServerLimitsFollowsThePublishedCaps(t *testing.T) {
	c := &Client{}
	c.noteServerLimits(serverSizeInfo{
		MaxIndexBytes:      32 << 20,
		MaxWallRecordBytes: 768 << 10,
		MaxWallChainBytes:  48 << 20,
		MaxWallRecords:     4096,
		MaxClients:         32,
	})
	if c.publishedIndexLimit() != 32<<20 || c.publishedWallRecordLimit() != 768<<10 {
		t.Fatalf("stored index %d wall %d", c.publishedIndexLimit(), c.publishedWallRecordLimit())
	}
	plan := c.wallFetchPlan()
	if plan.pages != 32 || plan.records != 4096 || plan.pageBytes <= clientWallPageDefault {
		t.Fatalf("wall plan %+v", plan)
	}
	if c.indexDownloadLimit() < 32<<20 || c.indexDownloadLimit() > clientIndexBodyCeiling {
		t.Fatalf("index download %d", c.indexDownloadLimit())
	}
}

// TestNoteServerLimitsIgnoresOutOfRange checks that a hostile or broken
// publication cannot raise the client caps past the server bounds.
func TestNoteServerLimitsIgnoresOutOfRange(t *testing.T) {
	c := &Client{}
	c.noteServerLimits(serverSizeInfo{
		MaxIndexBytes:      1 << 30,
		MaxWallRecordBytes: 8 << 20,
		MaxWallChainBytes:  1 << 40,
		MaxWallRecords:     7,
		MaxClients:         1 << 20,
	})
	if c.publishedIndexLimit() != 0 || c.publishedWallRecordLimit() != 0 {
		t.Fatal("out-of-range limits were stored")
	}
	if c.wallFetchPlan().pages != clientWallPagesDefault {
		t.Fatal("out-of-range record count changed the page loop")
	}
}

// TestWallFetchPlanCoversARaisedRecordCount checks that 16384 records need
// more than the old 32-page loop.
func TestWallFetchPlanCoversARaisedRecordCount(t *testing.T) {
	c := &Client{}
	c.noteServerLimits(serverSizeInfo{
		MaxWallRecordBytes: 768 << 10,
		MaxWallChainBytes:  48 << 20,
		MaxWallRecords:     16384,
	})
	plan := c.wallFetchPlan()
	if plan.pages != 128 {
		t.Fatalf("pages %d", plan.pages)
	}
}
