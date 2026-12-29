//go:build linux

package main

import (
	"net/http"
	"testing"
	"time"

	"f2f/internal/protocol"
)

// TestIndexRefreshDuePacesMissingAndAgingIndexes checks the two ask reasons:
// a copy near the end of its life, and a present client who has not sent one.
func TestIndexRefreshDuePacesMissingAndAgingIndexes(t *testing.T) {
	if indexMissingGrace != 2*time.Hour || indexAskWindow != 32*time.Minute || indexMissingEvery != 8*time.Hour {
		t.Fatalf("schedule grace %s window %s every %s", indexMissingGrace, indexAskWindow, indexMissingEvery)
	}
	const ttl = int64(128 * 3600)
	now := int64(1_700_000_000)
	due, ask := indexRefreshDue(now, 0, false, indexAsk{}, ttl, 0)
	if due || ask.next != now+int64(indexMissingGrace/time.Second) {
		t.Fatalf("first sight due=%v next=%d", due, ask.next)
	}
	due, ask = indexRefreshDue(ask.next-1, 0, false, ask, ttl, 0)
	if due {
		t.Fatal("grace should stay quiet")
	}
	due, ask = indexRefreshDue(ask.next, 0, false, ask, ttl, 0)
	if !due || ask.until <= ask.next-int64(indexMissingEvery/time.Second) {
		t.Fatalf("first ask due=%v %+v", due, ask)
	}
	fired := ask
	due, ask = indexRefreshDue(fired.until-1, 0, false, fired, ttl, 0)
	if !due {
		t.Fatal("the ask should stay up for a short window")
	}
	due, _ = indexRefreshDue(fired.until, 0, false, fired, ttl, 0)
	if due {
		t.Fatal("after the window the ask should wait")
	}
	due, _ = indexRefreshDue(fired.next, 0, false, fired, ttl, 0)
	if !due {
		t.Fatal("a client who still has no index should be asked again")
	}

	fresh := now - 3600
	due, _ = indexRefreshDue(now, fresh, true, fired, ttl, 0)
	if due {
		t.Fatal("a fresh index should not be asked")
	}
	lead := indexRefreshLeadSec(ttl)
	aging := now - (ttl - lead)
	due, _ = indexRefreshDue(now, aging, true, fired, ttl, 0)
	if !due {
		t.Fatal("an index inside the lead should be asked")
	}
	shortLead := indexRefreshLeadSec(3600)
	if shortLead >= 3600 || shortLead != 900 {
		t.Fatalf("one-hour lifetime lead %d", shortLead)
	}
	spread := indexAskSpread("peer-a")
	if spread < 0 || spread >= 3600 || indexAskSpread("peer-a") != spread {
		t.Fatalf("spread %d", spread)
	}
	due, ask = indexRefreshDue(now, 0, false, indexAsk{}, ttl, spread)
	if due || ask.next != now+int64(indexMissingGrace/time.Second)+spread {
		t.Fatalf("spread first sight next=%d", ask.next)
	}
	missed, keep := indexAskAfterLeave(indexAsk{until: 100, next: 500}, 40)
	if !keep || missed.next != 1 || missed.until != 0 {
		t.Fatalf("missed window %+v keep=%v", missed, keep)
	}
	kept, keep := indexAskAfterLeave(indexAsk{until: 100, next: 500}, 100)
	if !keep || kept.next != 500 {
		t.Fatalf("finished window %+v", kept)
	}
	if _, keep = indexAskAfterLeave(indexAsk{}, 1); keep {
		t.Fatal("empty ask should be dropped")
	}
	if indexAsksQuiet(false, "high") != true || indexAsksQuiet(false, "full") != true || indexAsksQuiet(false, "ok") || indexAsksQuiet(true, "full") {
		t.Fatal("quiet predicate")
	}
}

// TestPresenceAsksForAnIndex checks the header on an accepted heartbeat.
// A new peer waits. A peer with no index is asked once that wait is over.
// A fresh copy is not asked, and a copy inside the lead is.
func TestPresenceAsksForAnIndex(t *testing.T) {
	s, cid := wallChainFixture(t)
	s.indexTTLHours = defaultIndexTTLHours
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	rec := postPresence(s, cid, id, "", true)
	if rec.Code != http.StatusNoContent || rec.Header().Get(protocol.IndexRefreshHeader) != "" {
		t.Fatalf("first presence: %d header %q", rec.Code, rec.Header().Get(protocol.IndexRefreshHeader))
	}
	rec = postPresence(s, cid, id, "", true)
	if rec.Header().Get(protocol.IndexRefreshHeader) != "" {
		t.Fatal("grace presence asked for an index")
	}
	s.mu.Lock()
	s.indexAsk[cid+"|"+id.ID] = indexAsk{next: time.Now().Unix() - 1}
	s.mu.Unlock()
	rec = postPresence(s, cid, id, "", true)
	if rec.Header().Get(protocol.IndexRefreshHeader) != "2" {
		t.Fatal("missing index was not asked")
	}

	c := s.communities[cid]
	c.mu.Lock()
	c.indexes[id.ID] = []byte{1}
	c.indexTS[id.ID] = time.Now().Unix()
	c.mu.Unlock()
	rec = postPresence(s, cid, id, "", true)
	if rec.Header().Get(protocol.IndexRefreshHeader) != "" || rec.Header().Get(protocol.IndexHeldHeader) != "1" {
		t.Fatalf("fresh index refresh=%q held=%q", rec.Header().Get(protocol.IndexRefreshHeader), rec.Header().Get(protocol.IndexHeldHeader))
	}
	if rec.Header().Get(protocol.WallRevHeader) == "" || rec.Header().Get(protocol.SignalHeader) != "0" {
		t.Fatalf("hints wall=%q signal=%q", rec.Header().Get(protocol.WallRevHeader), rec.Header().Get(protocol.SignalHeader))
	}
	c.mu.Lock()
	c.indexTS[id.ID] = time.Now().Add(-time.Duration(defaultIndexTTLHours)*time.Hour + time.Hour).Unix()
	c.mu.Unlock()
	rec = postPresence(s, cid, id, "", true)
	if rec.Header().Get(protocol.IndexRefreshHeader) != "1" || rec.Header().Get(protocol.IndexHeldHeader) != "" {
		t.Fatal("aging index was not asked")
	}
}

// TestPresenceStaysQuietWhenIndexMemoryIsFull checks that a due ask is not
// sent while the RAM budget is full, and that it returns when the budget does.
func TestPresenceStaysQuietWhenIndexMemoryIsFull(t *testing.T) {
	s, cid := wallChainFixture(t)
	s.indexTTLHours = defaultIndexTTLHours
	s.indexBytes = 1 << 40
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if rec := postPresence(s, cid, id, "", true); rec.Header().Get(protocol.IndexRefreshHeader) != "" {
		t.Fatal("first presence asked under pressure")
	}
	s.mu.Lock()
	s.indexAsk[cid+"|"+id.ID] = indexAsk{next: 1}
	s.mu.Unlock()
	if rec := postPresence(s, cid, id, "", true); rec.Header().Get(protocol.IndexRefreshHeader) != "" {
		t.Fatal("full budget still asked")
	}
	s.indexBytes = 0
	if rec := postPresence(s, cid, id, "", true); rec.Header().Get(protocol.IndexRefreshHeader) != "2" {
		t.Fatal("ask did not resume")
	}
}

// TestPresenceUsesTheDiskReceipt checks that a persisted index uses its
// receipt time and does not ask while that copy is still fresh.
func TestPresenceUsesTheDiskReceipt(t *testing.T) {
	s, cid := wallChainFixture(t)
	s.persistIndexes = true
	s.indexTTLHours = defaultIndexTTLHours
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if rec := postPresence(s, cid, id, "", true); rec.Header().Get(protocol.IndexRefreshHeader) != "" {
		t.Fatal("missing disk index asked immediately")
	}
	ok, err := s.store.PutFileIndex(cid, id.ID, []byte{9}, 8)
	if err != nil || !ok {
		t.Fatalf("put index ok %v err %v", ok, err)
	}
	s.mu.Lock()
	s.indexAsk[cid+"|"+id.ID] = indexAsk{next: 1}
	s.mu.Unlock()
	if rec := postPresence(s, cid, id, "", true); rec.Header().Get(protocol.IndexRefreshHeader) != "" {
		t.Fatal("fresh disk index was asked")
	}
}
