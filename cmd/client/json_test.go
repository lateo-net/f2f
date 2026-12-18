package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestDecodeJSONRefusesABodyPastTheCap checks that a local POST cannot
// make the client read an unbounded JSON body.
func TestDecodeJSONRefusesABodyPastTheCap(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/bot", strings.NewReader(`{"message":"`+strings.Repeat("a", 64)+`"}`))
	var got struct {
		Message string `json:"message"`
	}
	if err := decodeJSON(req, 16, &got); err == nil {
		t.Fatal("oversized body accepted")
	}
	req = httptest.NewRequest(http.MethodPost, "/bot", bytes.NewReader([]byte(`{"message":"ok"}`)))
	if err := decodeJSON(req, 64, &got); err != nil || got.Message != "ok" {
		t.Fatalf("short body: %v %+v", err, got)
	}
}

// TestCommunityLookupMatchesIDOrName checks the three lookup rules used by the local UI.
func TestCommunityLookupMatchesIDOrName(t *testing.T) {
	c := &Client{config: Config{Communities: []CommunityConfig{
		{Name: "amis", ID: "aaa"},
		{Name: "travail", ID: "bbb"},
	}}}
	if comm, ok := c.communityByID("bbb"); !ok || comm.Name != "travail" {
		t.Fatalf("id lookup %+v %v", comm, ok)
	}
	if _, ok := c.communityByID("travail"); ok {
		t.Fatal("id lookup accepted a name")
	}
	if comm, ok := c.communityByIDOrName("amis"); !ok || comm.ID != "aaa" {
		t.Fatalf("name lookup %+v %v", comm, ok)
	}
	if comm, ok := c.communityByIDOrName("bbb"); !ok || comm.Name != "travail" {
		t.Fatalf("id-or-name %+v %v", comm, ok)
	}
	if _, ok := c.communityByIDOrName("absent"); ok {
		t.Fatal("unknown community matched")
	}
}
