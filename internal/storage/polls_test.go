package storage

import (
	"errors"
	"path/filepath"
	"testing"

	"f2f/internal/protocol"
)

const (
	testPollCommunity = "0000000000000000000000000000000000000000000000000000000000000001"
	testPollMember    = "0000000000000000000000000000000000000000000000000000000000000002"
	testPollModerator = "0000000000000000000000000000000000000000000000000000000000000003"
	testPollOther     = "0000000000000000000000000000000000000000000000000000000000000004"
)

func newPollStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.CreateCommunity(testPollCommunity, testPollModerator, ""); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCommunityItemLimitsAndArchiveLifecycle(t *testing.T) {
	s := newPollStore(t)
	bodyA := []byte("encrypted-poll-a")
	bodyB := []byte("encrypted-poll-b")

	first, err := s.CreateCommunityItem(testPollCommunity, protocol.CommunityItemPoll, testPollMember, bodyA, false, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !protocol.ValidCommunityItemID(first.ID) {
		t.Fatalf("invalid generated id %q", first.ID)
	}
	if _, err := s.CreateCommunityItem(testPollCommunity, protocol.CommunityItemPoll, testPollMember, bodyB, false, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateCommunityItem(testPollCommunity, protocol.CommunityItemPoll, testPollMember, []byte("encrypted-poll-c"), false, 2); !errors.Is(err, ErrCommunityItemActiveLimit) {
		t.Fatalf("third active poll error = %v", err)
	}
	if _, err := s.CreateCommunityItem(testPollCommunity, protocol.CommunityItemPoll, testPollModerator, []byte("encrypted-moderator-poll"), false, 2); err != nil {
		t.Fatalf("moderator should be exempt from limit: %v", err)
	}

	active, err := s.ListCommunityItems(testPollCommunity, protocol.CommunityItemPoll, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 3 {
		t.Fatalf("active polls = %d, want 3 (two member polls plus moderator poll)", len(active))
	}
	archived, err := s.ListCommunityItems(testPollCommunity, protocol.CommunityItemPoll, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(archived) != 0 {
		t.Fatalf("archives before archive action = %d", len(archived))
	}

	if _, err := s.SetCommunityItemState(testPollCommunity, protocol.CommunityItemPoll, first.ID, testPollMember, protocol.CommunityItemArchive); err != nil {
		t.Fatal(err)
	}
	active, err = s.ListCommunityItems(testPollCommunity, protocol.CommunityItemPoll, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 2 {
		t.Fatalf("active polls after archive = %d, want 2", len(active))
	}
	archived, err = s.ListCommunityItems(testPollCommunity, protocol.CommunityItemPoll, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(archived) != 1 || archived[0].ID != first.ID || string(archived[0].Body) != string(bodyA) {
		t.Fatalf("archived poll = %+v", archived)
	}

	if _, err := s.SetCommunityItemState(testPollCommunity, protocol.CommunityItemPoll, first.ID, testPollOther, protocol.CommunityItemDelete); !errors.Is(err, ErrCommunityItemNotAllowed) {
		t.Fatalf("other member delete error = %v", err)
	}
	if _, err := s.SetCommunityItemState(testPollCommunity, protocol.CommunityItemPoll, first.ID, testPollModerator, protocol.CommunityItemDelete); err != nil {
		t.Fatal(err)
	}
	archived, err = s.ListCommunityItems(testPollCommunity, protocol.CommunityItemPoll, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(archived) != 0 {
		t.Fatalf("deleted archived poll still visible: %+v", archived)
	}

	if _, err := s.CreateCommunityItem(testPollCommunity, protocol.CommunityItemPoll, testPollMember, []byte("encrypted-poll-d"), false, 2); err != nil {
		t.Fatalf("archive/delete should free an active slot: %v", err)
	}
}

func TestCommunityItemKindAndCommunityIsolation(t *testing.T) {
	s := newPollStore(t)
	if _, err := s.CreateCommunityItem(testPollCommunity, protocol.CommunityItemPoll, testPollMember, []byte("poll"), false, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateCommunityItem(testPollCommunity, protocol.CommunityItemIdea, testPollMember, []byte("idea"), true, 2); err != nil {
		t.Fatal(err)
	}
	polls, err := s.ListCommunityItems(testPollCommunity, protocol.CommunityItemPoll, false)
	if err != nil {
		t.Fatal(err)
	}
	ideas, err := s.ListCommunityItems(testPollCommunity, protocol.CommunityItemIdea, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(polls) != 1 || len(ideas) != 1 || polls[0].Kind != protocol.CommunityItemPoll || ideas[0].Kind != protocol.CommunityItemIdea {
		t.Fatalf("polls=%+v ideas=%+v", polls, ideas)
	}
	if !ideas[0].Anonymous {
		t.Fatal("anonymous idea flag was not preserved")
	}
}
