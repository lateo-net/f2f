package storage

import (
	"errors"
	"testing"
	"time"

	"f2f/internal/protocol"
)

func TestCommunityItemVotesAndReactionsLifecycle(t *testing.T) {
	s := newPollStore(t)
	poll, err := s.CreateCommunityItem(testPollCommunity, protocol.CommunityItemPoll, testPollMember, []byte("poll-body"), false, 2)
	if err != nil {
		t.Fatal(err)
	}
	idea, err := s.CreateCommunityItem(testPollCommunity, protocol.CommunityItemIdea, testPollMember, []byte("idea-body"), true, 2)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	if err := s.SetCommunityItemResponse(testPollCommunity, protocol.CommunityItemPoll, poll.ID, protocol.CommunityItemVote, testPollMember, []byte("vote-a"), now); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCommunityItemResponse(testPollCommunity, protocol.CommunityItemPoll, poll.ID, protocol.CommunityItemVote, testPollOther, []byte("vote-b"), now+1); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCommunityItemResponse(testPollCommunity, protocol.CommunityItemPoll, poll.ID, protocol.CommunityItemVote, testPollMember, []byte("vote-a2"), now+2); err != nil {
		t.Fatal(err)
	}
	votes, err := s.ListCommunityItemResponses(testPollCommunity, protocol.CommunityItemPoll, protocol.CommunityItemVote, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(votes) != 2 {
		t.Fatalf("votes = %+v", votes)
	}
	for _, vote := range votes {
		if vote.PeerID == testPollMember && string(vote.Body) != "vote-a2" {
			t.Fatalf("vote was not replaced: %+v", vote)
		}
	}
	if err := s.SetCommunityItemResponse(testPollCommunity, protocol.CommunityItemIdea, idea.ID, protocol.CommunityItemReaction, testPollOther, []byte("reaction"), now+3); err != nil {
		t.Fatal(err)
	}
	reactions, err := s.ListCommunityItemResponses(testPollCommunity, protocol.CommunityItemIdea, protocol.CommunityItemReaction, false)
	if err != nil || len(reactions) != 1 || string(reactions[0].Body) != "reaction" {
		t.Fatalf("reactions = %+v, %v", reactions, err)
	}
	if err := s.SetCommunityItemResponse(testPollCommunity, protocol.CommunityItemIdea, idea.ID, protocol.CommunityItemVote, testPollOther, []byte("bad"), now); err == nil {
		t.Fatal("vote on an idea was accepted")
	}

	if _, err := s.SetCommunityItemState(testPollCommunity, protocol.CommunityItemPoll, poll.ID, testPollMember, protocol.CommunityItemArchive); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCommunityItemResponse(testPollCommunity, protocol.CommunityItemPoll, poll.ID, protocol.CommunityItemVote, testPollOther, []byte("late"), now+4); !errors.Is(err, ErrCommunityItemArchived) {
		t.Fatalf("archived vote error = %v", err)
	}
	active, err := s.ListCommunityItemResponses(testPollCommunity, protocol.CommunityItemPoll, protocol.CommunityItemVote, false)
	if err != nil || len(active) != 0 {
		t.Fatalf("active votes after archive = %+v, %v", active, err)
	}
	archived, err := s.ListCommunityItemResponses(testPollCommunity, protocol.CommunityItemPoll, protocol.CommunityItemVote, true)
	if err != nil || len(archived) != 2 {
		t.Fatalf("archived votes = %+v, %v", archived, err)
	}
	if _, err := s.SetCommunityItemState(testPollCommunity, protocol.CommunityItemPoll, poll.ID, testPollModerator, protocol.CommunityItemDelete); err != nil {
		t.Fatal(err)
	}
	archived, err = s.ListCommunityItemResponses(testPollCommunity, protocol.CommunityItemPoll, protocol.CommunityItemVote, true)
	if err != nil || len(archived) != 0 {
		t.Fatalf("votes after delete = %+v, %v", archived, err)
	}
}

func TestCommunityItemResponseCap(t *testing.T) {
	s := newPollStore(t)
	poll, err := s.CreateCommunityItem(testPollCommunity, protocol.CommunityItemPoll, testPollMember, []byte("poll"), false, 2)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= CommunityItemResponseCap; i++ {
		if err := s.SetCommunityItemResponse(testPollCommunity, protocol.CommunityItemPoll, poll.ID, protocol.CommunityItemVote, testReportPeer(2000+i), []byte("vote"), time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetCommunityItemResponse(testPollCommunity, protocol.CommunityItemPoll, poll.ID, protocol.CommunityItemVote, testReportPeer(9999), []byte("vote"), time.Now().Unix()); !errors.Is(err, ErrCommunityItemResponseLimit) {
		t.Fatalf("response cap error = %v", err)
	}
	if err := s.SetCommunityItemResponse(testPollCommunity, protocol.CommunityItemPoll, poll.ID, protocol.CommunityItemVote, testReportPeer(2001), []byte("changed"), time.Now().Unix()); err != nil {
		t.Fatalf("existing member should be allowed to change: %v", err)
	}
}
