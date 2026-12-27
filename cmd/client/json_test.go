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

// TestDecodeJSONRejectsTrailingData checks that a valid JSON prefix cannot
// hide a second value or arbitrary unread request bytes.
func TestDecodeJSONRejectsTrailingData(t *testing.T) {
	for _, body := range []string{
		`{"message":"ok"}garbage`,
		`{"message":"ok"}{"message":"again"}`,
		`{"message":"ok"} {}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/bot", strings.NewReader(body))
		var got struct {
			Message string `json:"message"`
		}
		if err := decodeJSON(req, 128, &got); err == nil {
			t.Fatalf("trailing data accepted in %q", body)
		}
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

// TestCanonicalCommunityScopeRejectsAmbiguousKeys checks that a display name
// cannot select a community when an identifier or another name collides.
func TestCanonicalCommunityScopeRejectsAmbiguousKeys(t *testing.T) {
	tests := []struct {
		name  string
		comms []CommunityConfig
		key   string
	}{
		{
			name: "duplicate display names",
			comms: []CommunityConfig{
				{Name: "shared", ID: "aaa"},
				{Name: "shared", ID: "bbb"},
			},
			key: "shared",
		},
		{
			name: "duplicate identifiers",
			comms: []CommunityConfig{
				{Name: "one", ID: "aaa"},
				{Name: "two", ID: "aaa"},
			},
			key: "aaa",
		},
		{
			name: "name identifier collision",
			comms: []CommunityConfig{
				{Name: "bbb", ID: "aaa"},
				{Name: "two", ID: "bbb"},
			},
			key: "bbb",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if id, ok := canonicalCommunityScope(tt.comms, tt.key); ok {
				t.Fatalf("ambiguous key %q resolved to %q", tt.key, id)
			}
		})
	}
	comms := []CommunityConfig{{Name: "legacy", ID: "aaa"}, {Name: "other", ID: "bbb"}}
	if id, ok := canonicalCommunityScope(comms, "legacy"); !ok || id != "aaa" {
		t.Fatalf("unique legacy name = %q, %v", id, ok)
	}
}
