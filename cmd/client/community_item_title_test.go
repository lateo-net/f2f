package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"f2f/internal/index"
	"f2f/internal/protocol"
)

func TestCommunityItemIdeaTitleRead(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	cid := strings.Repeat("a", 64)
	secret := "a-test-community-secret"
	comm := CommunityConfig{ID: cid, Name: "test", Secret: secret}
	explicitBlob, err := index.EncryptWall(secret, communityItemPlain{Title: "Titre explicite", Text: "Corps complet"})
	if err != nil {
		t.Fatal(err)
	}
	fallbackBlob, err := index.EncryptWall(secret, communityItemPlain{Text: "Première phrase. Suite"})
	if err != nil {
		t.Fatal(err)
	}
	explicitID := strings.Repeat("b", 32)
	fallbackID := strings.Repeat("c", 32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []protocol.CommunityItemView{
			{ID: explicitID, Kind: protocol.CommunityItemIdea, Body: base64.StdEncoding.EncodeToString(explicitBlob), CreatedAt: time.Now().Unix()},
			{ID: fallbackID, Kind: protocol.CommunityItemIdea, Body: base64.StdEncoding.EncodeToString(fallbackBlob), CreatedAt: time.Now().Unix()},
		}, "count": 2})
	}))
	defer server.Close()

	result, err := c.readCommunityItems(comm, server.URL, protocol.CommunityItemIdea, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("items = %+v", result.Items)
	}
	for _, item := range result.Items {
		switch item.ID {
		case explicitID:
			if item.Title != "Titre explicite" || item.Body != "Corps complet" {
				t.Fatalf("explicit title item = %+v", item)
			}
		case fallbackID:
			if item.Title != "Première phrase." || item.Body != "Suite" {
				t.Fatalf("fallback title item = %+v", item)
			}
		}
	}
}
