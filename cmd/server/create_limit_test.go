//go:build linux

package main

import "testing"

// TestCanCreateAllowsThenCaps checks a fresh server (nil counter map)
// accepts creations until the daily cap, then refuses.
func TestCanCreateAllowsThenCaps(t *testing.T) {
	s := &Server{maxCreates: 2}
	if !s.canCreate("127.0.0.1") {
		t.Fatal("first check should allow a creation")
	}
	s.recordCreate("127.0.0.1")
	s.recordCreate("127.0.0.1")
	if s.canCreate("127.0.0.1") {
		t.Fatal("cap of 2 should refuse the next creation")
	}
	if !s.canCreate("10.0.0.8") {
		t.Fatal("another IP should still be allowed")
	}
}
