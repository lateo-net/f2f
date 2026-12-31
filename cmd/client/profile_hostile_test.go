package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	clientapi "f2f/internal/client"
)

// TestProfileReceptionSanitizesAndMarksHostile checks that a non-conforming
// PROFILE is not discarded: its display text is safe and truncated, and the
// UI receives a persistent hostile marker.
func TestProfileReceptionSanitizesAndMarksHostile(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const (
		peer      = "abcdabcdabcdabcd"
		community = "community"
	)
	c.mu.Lock()
	c.config.Communities = []CommunityConfig{{ID: community}}
	c.peers = map[string][]PeerView{community: {{PeerID: peer}}}
	c.mu.Unlock()

	payload, err := json.Marshal(map[string]any{
		"name":        strings.Repeat("é", 17),
		"description": "une\ndeux\ntroix",
	})
	if err != nil {
		t.Fatal(err)
	}
	c.handleProfile(peer, community, payload)
	got := c.profiles[community][peer]
	if got.Name != strings.Repeat("é", 16) || !got.NameHostile {
		t.Fatalf("received name = %q, flags = %+v", got.Name, got)
	}
	if got.Description != "une\ndeux" || !got.DescriptionHostile {
		t.Fatalf("received description = %q, flags = %+v", got.Description, got)
	}
	if !utf8.ValidString(got.Name) || utf8.RuneCountInString(got.Name) > 16 {
		t.Fatalf("unsafe received name: %q", got.Name)
	}
	if ui := c.profilesForUI()[community][peer]; ui["hostile"] != true {
		t.Fatalf("hostile marker missing from UI profile: %+v", ui)
	}

	// A later conforming PROFILE clears both reception warnings.
	c.mu.Lock()
	c.profileAt[community][peer] = time.Now().Add(-profileGap - time.Second)
	c.mu.Unlock()
	c.handleProfile(peer, community, []byte(`{"name":"Ada","description":"Bonjour"}`))
	got = c.profiles[community][peer]
	if got.Name != "Ada" || got.Description != "Bonjour" || got.NameHostile || got.DescriptionHostile {
		t.Fatalf("conforming update did not clear warnings: %+v", got)
	}

	// Null is present but invalid, unlike an omitted description in an older
	// payload. It must not silently preserve a hostile-looking value.
	c.mu.Lock()
	c.profileAt[community][peer] = time.Now().Add(-profileGap - time.Second)
	c.mu.Unlock()
	c.handleProfile(peer, community, []byte(`{"name":null,"description":null}`))
	got = c.profiles[community][peer]
	if got.Name != "" || got.Description != "" || !got.NameHostile || !got.DescriptionHostile {
		t.Fatalf("null profile fields were not flagged: %+v", got)
	}
}

// TestPresenceReceptionSanitizesAndMarksHostile checks the signed-presence path
// independently from PROFILE, including the persisted UI marker.
func TestPresenceReceptionSanitizesAndMarksHostile(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const (
		peer      = "abcdabcdabcdabcd"
		community = "community"
	)
	c.mu.Lock()
	changed := c.notePresenceProfile(peer, community, strings.Repeat("x", 17))
	c.mu.Unlock()
	if !changed {
		t.Fatal("non-conforming presence name was ignored")
	}
	got := c.profiles[community][peer]
	if got.Name != strings.Repeat("x", 16) || !got.PresenceNameHostile {
		t.Fatalf("presence profile = %+v", got)
	}
	if ui := c.profilesForUI()[community][peer]; ui["hostile"] != true {
		t.Fatalf("presence hostile marker missing: %+v", ui)
	}

	c.mu.Lock()
	changed = c.notePresenceProfile(peer, community, "Ada")
	c.mu.Unlock()
	if !changed {
		t.Fatal("conforming presence did not update the profile")
	}
	got = c.profiles[community][peer]
	if got.Name != "Ada" || got.PresenceNameHostile {
		t.Fatalf("conforming presence did not clear its warning: %+v", got)
	}
}

// TestPeerEventRefreshesSanitizedProfile checks that a pushed nickname updates
// both the peer view and the persisted profile, including its warning.
func TestPeerEventRefreshesSanitizedProfile(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.indexPaused.Store(true)
	const (
		peer      = "abcdabcdabcdabcd"
		community = "community"
	)
	c.config.Communities = []CommunityConfig{{ID: community, Name: "community", Secret: "secret"}}
	c.applyPeerEvents(community, clientapi.PeerEventPage{Events: []clientapi.PeerEvent{{
		PeerID: peer, Name: strings.Repeat("z", 17), Online: true,
	}}})
	c.mu.RLock()
	view := c.peers[community][0]
	profile := c.profiles[community][peer]
	c.mu.RUnlock()
	if view.Name != strings.Repeat("z", 16) || !view.NameHostile || profile.Name != view.Name || !profile.PresenceNameHostile {
		t.Fatalf("event did not sanitize both views: view=%+v profile=%+v", view, profile)
	}

	c.applyPeerEvents(community, clientapi.PeerEventPage{Events: []clientapi.PeerEvent{{
		PeerID: peer, Name: "Ada", Online: true,
	}}})
	c.mu.RLock()
	view = c.peers[community][0]
	profile = c.profiles[community][peer]
	c.mu.RUnlock()
	if view.Name != "Ada" || view.NameHostile || profile.Name != "Ada" || profile.PresenceNameHostile {
		t.Fatalf("conforming event left stale profile data: view=%+v profile=%+v", view, profile)
	}
}

// TestProfileSettingsAndHostileBadgeAreInThePage checks the visible input
// constraints and the reception warning renderer.
func TestProfileSettingsAndHostileBadgeAreInThePage(t *testing.T) {
	for _, want := range []string{
		`maxlength="16"`,
		`rows="2" maxlength="32"`,
		`function hostileMark`,
		`Potentiellement hostile`,
		`hostileMark(p, p.peer_id, currentCommunity())`,
	} {
		if !strings.Contains(homePage, want) {
			t.Fatalf("settings page missing %q", want)
		}
	}
}
