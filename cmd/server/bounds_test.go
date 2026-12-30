//go:build linux

package main

import (
	"fmt"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

// TestLimiterMapsRefuseOnlyNewKeysAtCapacity checks that every limiter entry
// point keeps an existing bucket and refuses a new key when the map is full.
func TestLimiterMapsRefuseOnlyNewKeysAtCapacity(t *testing.T) {
	tests := []struct {
		name    string
		install func(*Server, map[string]*rate.Limiter)
		allow   func(*Server, string) bool
	}{
		{
			name:    "allowLimiter",
			install: func(s *Server, m map[string]*rate.Limiter) { s.indexPostLimiter = m },
			allow: func(s *Server, key string) bool {
				return s.allowLimiter(&s.indexPostLimiter, key, rate.Every(time.Second), 1)
			},
		},
		{
			name:    "allowNamed",
			install: func(s *Server, m map[string]*rate.Limiter) { s.writeLimiter = m },
			allow: func(s *Server, key string) bool {
				return s.allowNamed(&s.writeLimiter, key, 4, 48)
			},
		},
		{
			name:    "allowTemplateWrite",
			install: func(s *Server, m map[string]*rate.Limiter) { s.templateWriteLimiter = m },
			allow: func(s *Server, key string) bool {
				return s.allowTemplateWrite(key)
			},
		},
		{
			name:    "allowIndex",
			install: func(s *Server, m map[string]*rate.Limiter) { s.ipLimiter = m },
			allow:   func(s *Server, key string) bool { return s.allowIndex(key) },
		},
		{
			name:    "allowModerate",
			install: func(s *Server, m map[string]*rate.Limiter) { s.modTextLimit = m },
			allow:   func(s *Server, key string) bool { return s.allowModerate(key) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Server{}
			bucket := make(map[string]*rate.Limiter, maxLimiterEntries)
			for i := 0; i < maxLimiterEntries; i++ {
				bucket[fmt.Sprintf("key-%d", i)] = rate.NewLimiter(rate.Every(time.Hour), 1)
			}
			tt.install(s, bucket)
			existing := bucket["key-0"]
			if !tt.allow(s, "key-0") {
				t.Fatal("an existing key should retain its limiter")
			}
			if bucket["key-0"] != existing {
				t.Fatal("an existing key was replaced at capacity")
			}
			if tt.allow(s, "new-key") {
				t.Fatal("a new key should be refused at capacity")
			}
			if tt.allow(s, "key-0") {
				t.Fatal("refusing a new key reset the existing bucket")
			}
			if len(bucket) != maxLimiterEntries {
				t.Fatalf("limiter map grew to %d entries", len(bucket))
			}
		})
	}
}

// TestTimestampMapsRefuseNewKeysAtCapacity checks fail-closed behavior for
// the auxiliary maps without clearing any existing security counter.
func TestTimestampMapsRefuseNewKeysAtCapacity(t *testing.T) {
	now := time.Now()

	t.Run("verSeen", func(t *testing.T) {
		s := &Server{verSeen: make(map[string]time.Time, maxVerSeenEntries)}
		target := "peer|cid|reason|claimed"
		for i := 0; i < maxVerSeenEntries; i++ {
			key := fmt.Sprintf("key-%d", i)
			if i == 0 {
				key = target
			}
			s.verSeen[key] = now
		}
		s.logRejected("new-peer", "cid", "claimed", "reason")
		if _, ok := s.verSeen["new-peer|cid|reason|claimed"]; ok {
			t.Fatal("a new rejection key was inserted at capacity")
		}
		if len(s.verSeen) != maxVerSeenEntries {
			t.Fatalf("verSeen has %d entries", len(s.verSeen))
		}
		old := now.Add(-2 * time.Minute)
		s.verSeen[target] = old
		s.logRejected("peer", "cid", "claimed", "reason")
		if !s.verSeen[target].After(old) {
			t.Fatal("an existing rejection key was not updated")
		}
	})

	t.Run("infoNext", func(t *testing.T) {
		s := &Server{infoNext: make(map[string]time.Time, maxInfoNextEntries)}
		for i := 0; i < maxInfoNextEntries; i++ {
			s.infoNext[fmt.Sprintf("peer-%d", i)] = now.Add(time.Hour)
		}
		if s.allowInfo("new-peer") {
			t.Fatal("a new peer should be refused at capacity")
		}
		if len(s.infoNext) != maxInfoNextEntries {
			t.Fatalf("infoNext has %d entries", len(s.infoNext))
		}
		s.infoNext["peer-0"] = now.Add(-time.Second)
		if !s.allowInfo("peer-0") {
			t.Fatal("an existing peer should retain its deadline state")
		}
	})

	t.Run("hookOK", func(t *testing.T) {
		s := &Server{hookOK: make(map[string][]time.Time, maxHookOKEntries)}
		for i := 0; i < maxHookOKEntries; i++ {
			s.hookOK[fmt.Sprintf("cid-%d", i)] = []time.Time{now}
		}
		if s.allowHookEvent("new-cid", now) {
			t.Fatal("a new community should be refused at capacity")
		}
		if !s.allowHookEvent("cid-0", now) {
			t.Fatal("an existing community should keep its event budget")
		}
		if len(s.hookOK["cid-0"]) != 2 || len(s.hookOK) != maxHookOKEntries {
			t.Fatalf("hookOK state changed incorrectly: entries=%d events=%d", len(s.hookOK), len(s.hookOK["cid-0"]))
		}
	})

	t.Run("hookFail", func(t *testing.T) {
		s := &Server{hookFail: make(map[string][]time.Time, hookFailMapMax)}
		for i := 0; i < hookFailMapMax; i++ {
			s.hookFail[fmt.Sprintf("ip-%d", i)] = []time.Time{now}
		}
		if s.noteHookMiss("new-ip", now) {
			t.Fatal("a new address should be refused at capacity")
		}
		if !s.noteHookMiss("ip-0", now) {
			t.Fatal("an existing address should keep its miss budget")
		}
		if len(s.hookFail["ip-0"]) != 2 || len(s.hookFail) != hookFailMapMax {
			t.Fatalf("hookFail state changed incorrectly: entries=%d misses=%d", len(s.hookFail), len(s.hookFail["ip-0"]))
		}
	})

	t.Run("createCount", func(t *testing.T) {
		s := &Server{createCount: make(map[string][]int64, maxCreateCountEntries)}
		for i := 0; i < maxCreateCountEntries; i++ {
			s.createCount[fmt.Sprintf("ip-%d", i)] = []int64{now.Unix()}
		}
		if s.canCreate("new-ip") {
			t.Fatal("a new address should be refused at capacity")
		}
		if _, ok := s.reserveCreate("new-ip"); ok {
			t.Fatal("a new reservation should be refused at capacity")
		}
		s.recordCreate("new-ip")
		if _, ok := s.createCount["new-ip"]; ok {
			t.Fatal("recordCreate inserted a new key at capacity")
		}
		if reservation, ok := s.reserveCreate("ip-0"); !ok || reservation == 0 {
			t.Fatal("an existing address should retain its creation budget")
		}
		if len(s.createCount) != maxCreateCountEntries {
			t.Fatalf("createCount has %d entries", len(s.createCount))
		}
	})

	t.Run("wallFetches", func(t *testing.T) {
		s := &Server{wallFetches: make(map[string]*wallFetch, maxWallFetchEntries)}
		for i := 0; i < maxWallFetchEntries; i++ {
			s.wallFetches[fmt.Sprintf("ip-%d|cid", i)] = &wallFetch{at: []time.Time{now}, logged: now}
		}
		s.noteWallFetch("cid", "new-ip")
		if _, ok := s.wallFetches["new-ip|cid"]; ok {
			t.Fatal("a new wall-fetch key was inserted at capacity")
		}
		s.noteWallFetch("cid", "ip-0")
		if len(s.wallFetches["ip-0|cid"].at) != 2 || len(s.wallFetches) != maxWallFetchEntries {
			t.Fatalf("wallFetches state changed incorrectly: entries=%d requests=%d", len(s.wallFetches), len(s.wallFetches["ip-0|cid"].at))
		}
	})
}

// TestExpiredEntriesMakeRoomWithoutResettingLiveCounters checks that expiry
// pruning makes room for a new key while retaining live entries.
func TestExpiredEntriesMakeRoomWithoutResettingLiveCounters(t *testing.T) {
	now := time.Now()

	t.Run("hookFail", func(t *testing.T) {
		s := &Server{hookFail: make(map[string][]time.Time, hookFailMapMax)}
		for i := 0; i < hookFailMapMax; i++ {
			s.hookFail[fmt.Sprintf("ip-%d", i)] = []time.Time{now}
		}
		s.hookFail["ip-0"] = []time.Time{now.Add(-2 * time.Minute)}
		if !s.noteHookMiss("new-ip", now) {
			t.Fatal("an expired entry should make room for a new address")
		}
		if _, ok := s.hookFail["ip-0"]; ok {
			t.Fatal("expired hook failure entry was retained")
		}
		if len(s.hookFail["ip-1"]) != 1 || len(s.hookFail) != hookFailMapMax {
			t.Fatal("pruning reset a live hook failure counter")
		}
	})

	t.Run("createCount", func(t *testing.T) {
		s := &Server{createCount: make(map[string][]int64, maxCreateCountEntries)}
		for i := 0; i < maxCreateCountEntries; i++ {
			s.createCount[fmt.Sprintf("ip-%d", i)] = []int64{now.Unix()}
		}
		s.createCount["ip-0"] = []int64{now.Add(-25 * time.Hour).Unix()}
		if _, ok := s.reserveCreate("new-ip"); !ok {
			t.Fatal("an expired creation entry should make room")
		}
		if _, ok := s.createCount["ip-0"]; ok {
			t.Fatal("expired creation entry was retained")
		}
		if len(s.createCount["ip-1"]) != 1 || len(s.createCount) != maxCreateCountEntries {
			t.Fatal("pruning reset a live creation counter")
		}
	})

	t.Run("wallFetches", func(t *testing.T) {
		s := &Server{wallFetches: make(map[string]*wallFetch, maxWallFetchEntries)}
		for i := 0; i < maxWallFetchEntries; i++ {
			s.wallFetches[fmt.Sprintf("ip-%d|cid", i)] = &wallFetch{at: []time.Time{now}, logged: now}
		}
		s.wallFetches["ip-0|cid"] = &wallFetch{at: []time.Time{now.Add(-2 * time.Minute)}, logged: now.Add(-2 * time.Minute)}
		s.noteWallFetch("cid", "new-ip")
		if _, ok := s.wallFetches["ip-0|cid"]; ok {
			t.Fatal("expired wall-fetch entry was retained")
		}
		if len(s.wallFetches["ip-1|cid"].at) != 1 || len(s.wallFetches) != maxWallFetchEntries {
			t.Fatal("pruning reset a live wall-fetch counter")
		}
	})
}

// TestWallFetchPruningKeepsRecentlyUsedEntry checks that the explicit
// last-used timestamp prevents a live overflow episode from being discarded.
func TestWallFetchPruningKeepsRecentlyUsedEntry(t *testing.T) {
	now := time.Now()
	old := now.Add(-2 * time.Minute)
	entries := map[string]*wallFetch{
		"live|cid": {
			at:       []time.Time{old},
			logged:   old,
			spamAt:   old,
			last:     now,
			overflow: true,
			count:    wallFetchLimit(defaultMaxWallRecords) + 2,
		},
	}
	pruneWallFetches(entries, now.Add(-time.Minute))
	if _, ok := entries["live|cid"]; !ok {
		t.Fatal("a recently used wall-fetch entry was pruned")
	}
}

// TestWallFetchHistoryStaysBounded checks that repeated reloads from one key
// do not grow its timestamp slice, and that an idle saturated entry resets.
func TestWallFetchHistoryStaysBounded(t *testing.T) {
	s := &Server{}
	limit := s.wallFetchLimit()
	requests := limit + 100
	for i := 0; i < requests; i++ {
		s.noteWallFetch("cid", "192.0.2.1")
	}
	f := s.wallFetches["192.0.2.1|cid"]
	if f == nil {
		t.Fatal("wall-fetch entry was not recorded")
	}
	if len(f.at) != limit+1 || f.count != requests || !f.overflow || f.last.IsZero() {
		t.Fatalf("saturated history is not bounded: at=%d count=%d overflow=%v last=%v", len(f.at), f.count, f.overflow, f.last)
	}
	f.last = time.Now().Add(-2 * time.Minute)
	s.noteWallFetch("cid", "192.0.2.1")
	if f.overflow || len(f.at) != 1 || f.count != 1 {
		t.Fatalf("idle saturated history did not reset: at=%d count=%d overflow=%v", len(f.at), f.count, f.overflow)
	}
}
