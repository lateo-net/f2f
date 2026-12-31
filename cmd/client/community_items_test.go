package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"f2f/internal/index"
	"f2f/internal/protocol"
)

func TestCommunityItemReadDecryptsOnlyInClient(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	cid := strings.Repeat("a", 64)
	secret := "a-test-community-secret"
	comm := CommunityConfig{ID: cid, Name: "test", Secret: secret}
	c.config.Communities = []CommunityConfig{comm}
	plain := communityItemPlain{Text: "encrypted poll text"}
	blob, err := index.EncryptWall(secret, plain)
	if err != nil {
		t.Fatal(err)
	}
	itemID := strings.Repeat("b", 32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/community/polls" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.URL.Query().Get("community_signature") == "" || r.URL.Query().Get("signature") == "" {
			t.Error("missing signed read proof")
		}
		view := protocol.CommunityItemView{
			ID: itemID, Kind: protocol.CommunityItemPoll, Creator: c.identity.ID,
			Body: base64.StdEncoding.EncodeToString(blob), Mine: true, CreatedAt: time.Now().Unix(),
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []protocol.CommunityItemView{view}, "count": 1})
	}))
	defer server.Close()

	result, err := c.readCommunityItems(comm, server.URL, protocol.CommunityItemPoll, false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Count != 1 || len(result.Items) != 1 || result.Items[0].Body != plain.Text || !result.Items[0].Mine {
		t.Fatalf("read result = %+v", result)
	}
}

func TestCommunityItemStateKeepsActiveAndArchiveCountsSeparate(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	cid := strings.Repeat("a", 64)
	active := communityItemScope{Community: cid, Kind: protocol.CommunityItemPoll}
	archived := communityItemScope{Community: cid, Kind: protocol.CommunityItemPoll, Archived: true}
	c.communityItems[active] = []communityItemUI{{ID: "active", Body: "active"}}
	c.communityItemCounts[active] = 2
	c.communityItems[archived] = []communityItemUI{{ID: "archived", Body: "archived"}}
	c.communityItemCounts[archived] = 1
	c.communityItemArchiveLoaded[archived] = true
	c.communityItemVotes[active] = []communityItemVoteUI{{ItemID: "active", PeerID: "peer", Vote: 0}}
	c.communityItemVotes[archived] = []communityItemVoteUI{{ItemID: "archived", PeerID: "peer", Vote: 1}}
	c.communityItemReactions[active] = []communityItemReactionUI{{ItemID: "active", PeerID: "peer", Emoji: "thumbsup", On: true}}

	state := c.communityItemState()[cid]
	if state["poll_count"] != 2 || state["poll_archives_count"] != 1 {
		t.Fatalf("counts = %+v", state)
	}
	if !state["poll_archives_loaded"].(bool) {
		t.Fatal("archive loaded flag missing")
	}
	for _, key := range []string{"poll_votes", "poll_votes_archives", "idea_reactions"} {
		if _, ok := state[key]; !ok {
			t.Fatalf("response state key %q is missing", key)
		}
	}
}

func TestCommunityItemCreateEncryptsBody(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	cid := strings.Repeat("a", 64)
	secret := "a-test-community-secret"
	comm := CommunityConfig{ID: cid, Name: "test", Secret: secret}
	c.config.Communities = []CommunityConfig{comm}
	c.configGeneration = 1
	var posted []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/community/idea":
			posted, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		case "/v1/community/ideas":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "count": 0})
		case "/v1/community/ideas/reactions", "/v1/community/polls/votes":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"responses": []any{}, "count": 0})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c.config.ServerURL = server.URL

	if err := c.createCommunityItem(comm, server.URL, 1, protocol.CommunityItemIdea, "plaintext-marker", "titre-explicite", nil, true); err != nil {
		t.Fatal(err)
	}
	if len(posted) == 0 || strings.Contains(string(posted), "plaintext-marker") {
		t.Fatalf("plaintext reached server request: %s", posted)
	}
	var fields map[string]any
	if err := json.Unmarshal(posted, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["body"] == "" || fields["community_signature"] == "" {
		t.Fatalf("missing encrypted body or community proof: %+v", fields)
	}
	raw, err := base64.StdEncoding.DecodeString(fields["body"].(string))
	if err != nil {
		t.Fatal(err)
	}
	var plain communityItemPlain
	if err := index.DecryptWall(secret, raw, &plain); err != nil {
		t.Fatal(err)
	}
	if plain.Title != "titre-explicite" || plain.Text != "plaintext-marker" {
		t.Fatalf("decrypted title/body = %+v", plain)
	}
}

func TestCommunityItemReportsForbiddenClearsStaleMetadata(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	cid := strings.Repeat("a", 64)
	secret := "a-test-community-secret"
	comm := CommunityConfig{ID: cid, Name: "test", Secret: secret}
	c.config.Communities = []CommunityConfig{comm}
	c.configGeneration = 1
	c.creatorOf[cid] = true
	scope := communityItemScope{Community: cid, Kind: protocol.CommunityItemIdea}
	c.communityItemReports[scope] = []protocol.CommunityItemReport{{ItemID: strings.Repeat("b", 32), Kind: protocol.CommunityItemIdea, PeerID: c.identity.ID, At: 1}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not moderator", http.StatusForbidden)
	}))
	defer server.Close()
	c.config.ServerURL = server.URL

	if err := c.refreshCommunityItemReports(comm, server.URL, 1, protocol.CommunityItemIdea); err == nil {
		t.Fatal("expected the server refusal")
	}
	if len(c.communityItemReports[scope]) != 0 {
		t.Fatalf("stale reports remained: %+v", c.communityItemReports[scope])
	}
}

// TestCommunityItemTitleDerivation checks the first-sentence fallback and the
// separation of the remaining idea text.
func TestCommunityItemTitleDerivation(t *testing.T) {
	title, rest := splitCommunityItemTitle("Première phrase. Deuxième phrase.\nTroisième paragraphe")
	if title != "Première phrase." || rest != "Deuxième phrase.\nTroisième paragraphe" {
		t.Fatalf("title/rest = %q / %q", title, rest)
	}
	title, rest = splitCommunityItemTitle("Idée sans ponctuation")
	if title != "Idée sans ponctuation" || rest != "" {
		t.Fatalf("single paragraph title/rest = %q / %q", title, rest)
	}
}

// TestCommunityItemPollOptionLimit checks the shared sixteen-option boundary.
func TestCommunityItemPollOptionLimit(t *testing.T) {
	options := make([]string, protocol.MaxCommunityItemPollOptions)
	for i := range options {
		options[i] = fmt.Sprintf("option-%d", i)
	}
	if _, err := validateCommunityItemOptions(protocol.CommunityItemPoll, options); err != nil {
		t.Fatalf("sixteen options should be accepted: %v", err)
	}
	if _, err := validateCommunityItemOptions(protocol.CommunityItemPoll, append(options, "option-16")); err == nil {
		t.Fatal("seventeen options should be refused")
	}
}

// TestIdeaReactionsUseWallPostButton checks that the idea box reuses the
// reaction control rendered below Wall posts, not the composer's emoji button.
func TestIdeaReactionsUseWallPostButton(t *testing.T) {
	for _, needle := range []string{
		`function reactionBar(m, target)`,
		`return reactionBar({reactions: reactions, ts: item.id}`,
		`data-reaction="add"`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing shared Wall post reaction fragment %q", needle)
		}
	}
	if strings.Contains(homePage, `openEmojiPopup(open)`) {
		t.Fatal("the composer emoji button must not share the post reaction popup")
	}
}

func TestCommunityItemTabsAndArchiveControls(t *testing.T) {
	for _, needle := range []string{
		`data-tab="polls"`, `data-tab="ideas"`, `id="form-poll"`, `id="form-idea"`,
		`data-community-archives="poll"`, `data-community-archives="idea"`,
		`data-poll-vote`, `data-reaction="react"`, `scope: 'idea'`, `name="options"`,
		`class="poll-title"`, `poll-options-list`, `community-composer`, `community-items-display`, `polls-composer`, `ideas-composer`, `data-reaction="add"`,
		`return reactionBar({reactions: reactions, ts: item.id}`,
		`function paintCommunityItems()`, `/community-items-archives`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing UI fragment %q", needle)
		}
	}
}

// TestActionRowsAreSharedAndRightAligned checks the common action row and the
// semantic primary and danger variants.
func TestActionRowsAreSharedAndRightAligned(t *testing.T) {
	for _, needle := range []string{
		`class="msg-actions action-row"`,
		`.action-row { display: flex; flex-wrap: wrap; justify-content: flex-end;`,
		`.action-button.action-primary { background: #0b57d0;`,
		`.action-button.action-danger { background: #b91c1c;`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing shared action style %q", needle)
		}
	}
}

// TestReportButtonsShareStyle checks that wall, community-item and skin report
// buttons all use the same visible report style.
func TestReportButtonsShareStyle(t *testing.T) {
	for _, needle := range []string{
		`class="action-button action-report" id="template-report"`,
		`class="action-button action-report" data-wall="report"`,
		`class="action-button action-report" data-item-report="1"`,
		`.action-button.action-report { background: #c2410c;`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing shared report button style %q", needle)
		}
	}
}

// TestDeleteButtonsShareDangerStyle enforces the same visible label rule for
// every delete action, including the Wall and transfer controls.
func TestDeleteButtonsShareDangerStyle(t *testing.T) {
	for _, needle := range []string{
		`class="action-button action-danger" data-wall="delete"`,
		`class="action-button action-danger" data-item-action="delete"`,
		`class="action-button action-danger" id="template-remove"`,
		`action === 'delete' ? 'action-danger' : 'action-secondary'`,
		`.action-button.action-danger { background: #b91c1c;`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing shared delete button style %q", needle)
		}
	}
}

// TestPollActionsAndWallLayout checks that vote withdrawal joins the action
// row before moderation controls and that poll options have a hover style.
func TestPollActionsAndWallLayout(t *testing.T) {
	for _, needle := range []string{
		`var withdraw = '';`,
		`withdraw = pollResults.withdraw;`,
		`class="action-button action-secondary poll-withdraw" data-poll-vote="-1"`,
		`+ withdraw + communityItemActions(item, kind, archived, moderator)`,
		`class="ghost poll-option hover-border`,
		`.hover-border:hover`,
		`class="msg-actions action-row"`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing poll action or wall layout fragment %q", needle)
		}
	}
}

// TestCommunityItemPostsRenderPosterAvatar checks that community items use the
// same avatar renderer as Wall posts without exposing anonymous creators.
func TestCommunityItemPostsRenderPosterAvatar(t *testing.T) {
	for _, needle := range []string{
		`function communityItemAvatar(item, community)`,
		`if (item.anonymous) return avatarMarkup('anonymous-idea', '', community)`,
		`return avatarMarkup(item.creator || item.id, '', community)`,
		`'<article class="post community-item">' + avatar + '<div class="post-body">`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing community item avatar fragment %q", needle)
		}
	}
}
