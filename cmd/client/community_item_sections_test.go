package main

import (
	"strings"
	"testing"
)

// TestCommunityItemComposersAreSeparateSections checks that each display list
// is followed by its own collapsible composer section, like the Settings page.
func TestCommunityItemComposersAreSeparateSections(t *testing.T) {
	for _, panel := range []string{"polls", "ideas"} {
		list := strings.Index(homePage, `id="`+panel+`-list"`)
		composer := strings.Index(homePage, `id="`+panel+`-composer"`)
		if list < 0 || composer < 0 || list > composer {
			t.Fatalf("%s display and composer are not separate sections", panel)
		}
		needle := `id="` + panel + `-composer" class="dropdown community-composer" open`
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing collapsible composer section for %s", panel)
		}
	}
}
