package storage

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"f2f/internal/protocol"
)

// testReportPeer returns a distinct canonical peer identifier for cap tests.
func testReportPeer(n int) string {
	return fmt.Sprintf("%064x", n)
}

func TestCommunityItemReportsAndModeratorIgnore(t *testing.T) {
	s := newPollStore(t)
	item, err := s.CreateCommunityItem(testPollCommunity, protocol.CommunityItemIdea, testPollMember, []byte("encrypted-idea"), true, 2)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	if err := s.ReportCommunityItem(testPollCommunity, protocol.CommunityItemIdea, item.ID, testPollOther, now); err != nil {
		t.Fatal(err)
	}
	if err := s.ReportCommunityItem(testPollCommunity, protocol.CommunityItemIdea, item.ID, testPollOther, now+1); err != nil {
		t.Fatal(err)
	}
	if err := s.ReportCommunityItem(testPollCommunity, protocol.CommunityItemIdea, item.ID, testPollMember, now); !errors.Is(err, ErrCommunityItemOwnReport) {
		t.Fatalf("own report error = %v", err)
	}
	items, err := s.ListCommunityItems(testPollCommunity, protocol.CommunityItemIdea, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ReportCount != 1 {
		t.Fatalf("report count = %+v", items)
	}
	reports, err := s.ListCommunityItemReports(testPollCommunity, protocol.CommunityItemIdea)
	if err != nil {
		t.Fatal(err)
	}
	if len(reports) != 1 || reports[0].ItemID != item.ID || reports[0].PeerID != testPollOther {
		t.Fatalf("reports = %+v", reports)
	}
	if err := s.ClearCommunityItemReports(testPollCommunity, protocol.CommunityItemIdea, item.ID, testPollOther); !errors.Is(err, ErrCommunityItemNotAllowed) {
		t.Fatalf("member ignore error = %v", err)
	}
	if err := s.ClearCommunityItemReports(testPollCommunity, protocol.CommunityItemIdea, item.ID, testPollModerator); err != nil {
		t.Fatal(err)
	}
	reports, err = s.ListCommunityItemReports(testPollCommunity, protocol.CommunityItemIdea)
	if err != nil || len(reports) != 0 {
		t.Fatalf("reports after ignore = %+v, %v", reports, err)
	}

	if err := s.ReportCommunityItem(testPollCommunity, protocol.CommunityItemIdea, item.ID, testPollOther, now+2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCommunityItemState(testPollCommunity, protocol.CommunityItemIdea, item.ID, testPollModerator, protocol.CommunityItemDelete); err != nil {
		t.Fatal(err)
	}
	reports, err = s.ListCommunityItemReports(testPollCommunity, protocol.CommunityItemIdea)
	if err != nil || len(reports) != 0 {
		t.Fatalf("reports after delete = %+v, %v", reports, err)
	}
}

func TestCommunityItemReportCap(t *testing.T) {
	s := newPollStore(t)
	item, err := s.CreateCommunityItem(testPollCommunity, protocol.CommunityItemPoll, testPollMember, []byte("poll"), false, 2)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= CommunityItemReportCap+4; i++ {
		if err := s.ReportCommunityItem(testPollCommunity, protocol.CommunityItemPoll, item.ID, testReportPeer(1000+i), time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
	}
	reports, err := s.ListCommunityItemReports(testPollCommunity, protocol.CommunityItemPoll)
	if err != nil {
		t.Fatal(err)
	}
	if len(reports) != CommunityItemReportCap {
		t.Fatalf("stored reports = %d, want cap %d", len(reports), CommunityItemReportCap)
	}
}
