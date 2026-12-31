package main

import (
	"strings"
	"testing"

	"f2f/internal/i18n"
)

// TestComposerZonesStartCollapsedAndTitlesAreConsistent checks the three
// publication zones and their shared naming convention.
func TestComposerZonesStartCollapsedAndTitlesAreConsistent(t *testing.T) {
	for _, needle := range []string{
		`<details id="wall-composer-section" class="dropdown community-composer">`,
		`<details id="polls-composer" class="dropdown community-composer">`,
		`<details id="ideas-composer" class="dropdown community-composer">`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing collapsed composer zone %q", needle)
		}
	}
	fr := i18n.Dict("fr_FR")
	if got := fr["poll_composer_title"]; got != "Publier un nouveau sondage" {
		t.Fatalf("poll title = %q", got)
	}
	if got := fr["idea_composer_title"]; got != "Publier une nouvelle idée" {
		t.Fatalf("idea title = %q", got)
	}
	en := i18n.Dict("en_US")
	if got := en["poll_composer_title"]; got != "Publish a new poll" {
		t.Fatalf("English poll title = %q", got)
	}
	if got := en["idea_composer_title"]; got != "Publish a new idea" {
		t.Fatalf("English idea title = %q", got)
	}
}

// TestActiveCommunityIsRestoredAcrossRefreshes checks that the selected
// community is persisted and restored instead of being reset by a refresh.
func TestActiveCommunityIsRestoredAcrossRefreshes(t *testing.T) {
	for _, needle := range []string{
		`const activeCommunityKey = 'f2f-active-community'`,
		`function readActiveCommunity()`,
		`function writeActiveCommunity(cid)`,
		`readActiveCommunity()`,
		`writeActiveCommunity(sel.value)`,
		`writeActiveCommunity(this.value)`,
		`sessionStorage`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing active community persistence fragment %q", needle)
		}
	}
}

// TestCommunityCreationFormUsesOnlyNameAndSecret checks that the creation form
// does not expose or send the frozen community identifier.
func TestCommunityCreationFormUsesOnlyNameAndSecret(t *testing.T) {
	for _, forbidden := range []string{`data-ph="community_id"`, `id: field(form, 'id')`} {
		if strings.Contains(homePage, forbidden) {
			t.Fatalf("creation form still exposes identifier fragment %q", forbidden)
		}
	}
	if !strings.Contains(homePage, `await postJSON('/add-community', {name: field(form, 'name'), secret: field(form, 'secret')})`) {
		t.Fatal("creation must send only the community name and secret")
	}
}

// TestHoverAndWaitStylesAreScoped checks that the border treatment is limited
// to poll choices, changes only its color, and that the reaction picker stays
// above the tooltip. It also checks the wait rows used by the long operations.
func TestHoverAndWaitStylesAreScoped(t *testing.T) {
	if got := strings.Count(homePage, "hover-border"); got != 3 {
		t.Fatalf("hover-border should occur only in its two CSS selectors and the poll option, got %d", got)
	}
	if !strings.Contains(homePage, ".hover-border:hover,\n.hover-border:focus-visible { border-color: currentColor; }") {
		t.Fatal("hover treatment must change only the border color")
	}
	if strings.Contains(homePage, ".hover-border:hover,\n.hover-border:focus-visible { border-color: currentColor; border-width") {
		t.Fatal("hover treatment must not change border thickness")
	}
	if !strings.Contains(homePage, "#emoji-pop { position: fixed; z-index: 88;") ||
		!strings.Contains(homePage, "#tip { position: fixed; z-index: 80;") {
		t.Fatal("reaction picker must be above the tooltip")
	}
	for _, needle := range []string{
		"document.getElementById('search-wait')",
		"document.getElementById('template-upload-wait')",
		"document.getElementById('avatar-wait')",
		"function lockFormButtons(form)",
		"form.dataset.pendingCount",
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing pending/wait behavior %q", needle)
		}
	}
}
