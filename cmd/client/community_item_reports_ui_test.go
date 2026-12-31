package main

import (
	"strings"
	"testing"
)

// TestCommunityItemReportsStayInTopDialog checks that polls and ideas use the
// existing moderator dialog instead of adding a second report area to each tab.
func TestCommunityItemReportsStayInTopDialog(t *testing.T) {
	for _, forbidden := range []string{
		`id="polls-reports"`,
		`id="ideas-reports"`,
		`id="polls-reports-list"`,
		`id="ideas-reports-list"`,
		`function communityItemReportsHTML`,
	} {
		if strings.Contains(homePage, forbidden) {
			t.Fatalf("old bottom report area is still present: %s", forbidden)
		}
	}
	for _, needle := range []string{
		`id="reports-open"`,
		`id="reports-box"`,
		`function communityItemReportRows`,
		`function communityItemReportCard`,
		`T.reports_polls`,
		`T.reports_ideas`,
		`data-item-kind`,
		`communityItemPost(itemKind, '/community-items-ignore'`,
		`reportsShown[kind]`,
		`item.anonymous`,
		`communityItemAvatar(item, community)`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("top report dialog is missing %s", needle)
		}
	}
}
