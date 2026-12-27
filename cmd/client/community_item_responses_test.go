package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"f2f/internal/index"
	"f2f/internal/protocol"
)

func TestCommunityItemResponsesDecryptInClient(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	cid := strings.Repeat("a", 64)
	secret := "a-test-community-secret"
	comm := CommunityConfig{ID: cid, Name: "test", Secret: secret}
	itemID := strings.Repeat("b", 32)
	voteBlob, err := index.EncryptWall(secret, communityItemVotePlain{Vote: 1})
	if err != nil {
		t.Fatal(err)
	}
	reactionBlob, err := index.EncryptWall(secret, communityItemReactionPlain{Emoji: "thumbsup", On: true})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/community/polls/votes":
			_ = json.NewEncoder(w).Encode(map[string]any{"responses": []protocol.CommunityItemResponseView{{
				ItemID: itemID, Kind: protocol.CommunityItemPoll, PeerID: c.identity.ID,
				Body: base64.StdEncoding.EncodeToString(voteBlob), At: time.Now().Unix(),
			}}, "count": 1})
		case "/v1/community/ideas/reactions":
			_ = json.NewEncoder(w).Encode(map[string]any{"responses": []protocol.CommunityItemResponseView{{
				ItemID: itemID, Kind: protocol.CommunityItemIdea, PeerID: c.identity.ID,
				Body: base64.StdEncoding.EncodeToString(reactionBlob), At: time.Now().Unix(),
			}}, "count": 1})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	votes, err := c.readCommunityItemVotes(comm, server.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(votes) != 1 || votes[0].Vote != 1 || votes[0].ItemID != itemID {
		t.Fatalf("votes = %+v", votes)
	}
	reactions, err := c.readCommunityItemReactions(comm, server.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(reactions) != 1 || reactions[0].Emoji != "thumbsup" || !reactions[0].On {
		t.Fatalf("reactions = %+v", reactions)
	}
}

func TestCommunityItemResponseWritesAreEncrypted(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	cid := strings.Repeat("a", 64)
	secret := "a-test-community-secret"
	comm := CommunityConfig{ID: cid, Name: "test", Secret: secret}
	c.config.Communities = []CommunityConfig{comm}
	c.configGeneration = 1
	voteCh := make(chan []byte, 1)
	reactionCh := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			switch r.URL.Path {
			case "/v1/community/poll/vote":
				voteCh <- body
			case "/v1/community/idea/react":
				reactionCh <- body
			default:
				http.NotFound(w, r)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "votes") || strings.Contains(r.URL.Path, "reactions") {
			_ = json.NewEncoder(w).Encode(map[string]any{"responses": []any{}, "count": 0})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "count": 0})
	}))
	defer server.Close()
	c.config.ServerURL = server.URL
	pollID := strings.Repeat("b", 32)
	ideaID := strings.Repeat("c", 32)

	if err := c.voteCommunityItem(comm, server.URL, 1, pollID, 1); err != nil {
		t.Fatal(err)
	}
	if err := c.reactCommunityItem(comm, server.URL, 1, ideaID, "thumbsup", true); err != nil {
		t.Fatal(err)
	}

	var voteRequest map[string]any
	if err := json.Unmarshal(<-voteCh, &voteRequest); err != nil {
		t.Fatal(err)
	}
	voteRaw, err := base64.StdEncoding.DecodeString(voteRequest["body"].(string))
	if err != nil {
		t.Fatal(err)
	}
	var vote communityItemVotePlain
	if err := index.DecryptWall(secret, voteRaw, &vote); err != nil {
		t.Fatal(err)
	}
	if vote.Vote != 1 {
		t.Fatalf("decrypted vote = %+v", vote)
	}

	var reactionRequest map[string]any
	if err := json.Unmarshal(<-reactionCh, &reactionRequest); err != nil {
		t.Fatal(err)
	}
	reactionRaw, err := base64.StdEncoding.DecodeString(reactionRequest["body"].(string))
	if err != nil {
		t.Fatal(err)
	}
	var reaction communityItemReactionPlain
	if err := index.DecryptWall(secret, reactionRaw, &reaction); err != nil {
		t.Fatal(err)
	}
	if reaction.Emoji != "thumbsup" || !reaction.On {
		t.Fatalf("decrypted reaction = %+v", reaction)
	}
}
