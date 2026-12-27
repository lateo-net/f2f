package storage

import (
	"testing"

	"f2f/internal/protocol"
)

func TestCountCommunityItems(t *testing.T) {
	s := newPollStore(t)
	poll, err := s.CreateCommunityItem(testPollCommunity, protocol.CommunityItemPoll, testPollMember, []byte("poll"), false, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateCommunityItem(testPollCommunity, protocol.CommunityItemIdea, testPollMember, []byte("idea"), true, 2); err != nil {
		t.Fatal(err)
	}
	if count, err := s.CountCommunityItems(testPollCommunity, protocol.CommunityItemPoll, false); err != nil || count != 1 {
		t.Fatalf("active poll count = %d, %v", count, err)
	}
	if count, err := s.CountCommunityItems(testPollCommunity, protocol.CommunityItemIdea, false); err != nil || count != 1 {
		t.Fatalf("active idea count = %d, %v", count, err)
	}
	if _, err := s.SetCommunityItemState(testPollCommunity, protocol.CommunityItemPoll, poll.ID, testPollMember, protocol.CommunityItemArchive); err != nil {
		t.Fatal(err)
	}
	if count, err := s.CountCommunityItems(testPollCommunity, protocol.CommunityItemPoll, false); err != nil || count != 0 {
		t.Fatalf("active poll count after archive = %d, %v", count, err)
	}
	if count, err := s.CountCommunityItems(testPollCommunity, protocol.CommunityItemPoll, true); err != nil || count != 1 {
		t.Fatalf("archived poll count = %d, %v", count, err)
	}
	if _, err := s.SetCommunityItemState(testPollCommunity, protocol.CommunityItemPoll, poll.ID, testPollModerator, protocol.CommunityItemDelete); err != nil {
		t.Fatal(err)
	}
	if count, err := s.CountCommunityItems(testPollCommunity, protocol.CommunityItemPoll, true); err != nil || count != 0 {
		t.Fatalf("archived poll count after delete = %d, %v", count, err)
	}
}
