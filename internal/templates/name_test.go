package templates

import "testing"

// TestCapitalizeNameMakesOneLabel checks that case and extra spaces do not
// produce a second theme name.
func TestCapitalizeNameMakesOneLabel(t *testing.T) {
	if got := CapitalizeName("  asimov "); got != "Asimov" {
		t.Fatalf("asimov -> %q", got)
	}
	if got := CapitalizeName("ASIMOV"); got != "Asimov" {
		t.Fatalf("ASIMOV -> %q", got)
	}
	if got := CapitalizeName("marc aurèle"); got != "Marc Aurèle" {
		t.Fatalf("marc aurèle -> %q", got)
	}
}

// TestCollapseKeepsTheNewestCopy checks that two spellings of one name become
// a single capitalized entry, and that the older id is the one to delete.
func TestCollapseKeepsTheNewestCopy(t *testing.T) {
	rows := []map[string]string{
		{"id": "newer", "name": "asimov", "created_at": "200"},
		{"id": "older", "name": "Asimov", "created_at": "100"},
		{"id": "light", "name": "light", "created_at": "999"},
		{"id": "gunnm-new", "name": "Gunnm", "created_at": "50"},
		{"id": "gunnm-old", "name": "Gunnm", "created_at": "40"},
	}
	shown, replace := Collapse(rows)
	if len(shown) != 2 {
		t.Fatalf("shown = %#v", shown)
	}
	if shown[0]["id"] != "newer" || shown[0]["name"] != "Asimov" {
		t.Fatalf("first = %#v", shown[0])
	}
	if shown[1]["id"] != "gunnm-new" || shown[1]["name"] != "Gunnm" {
		t.Fatalf("second = %#v", shown[1])
	}
	if replace["older"] != "newer" || replace["gunnm-old"] != "gunnm-new" {
		t.Fatalf("replace = %#v", replace)
	}
	if _, dropLight := replace["light"]; dropLight {
		t.Fatal("built-in light must stay")
	}
}

// TestCollapseMapsAReservedNameToTheBuiltin checks that an uploaded Waste
// is hidden and that its id is retargeted to the shipped appearance.
func TestCollapseMapsAReservedNameToTheBuiltin(t *testing.T) {
	rows := []map[string]string{
		{"id": "waste", "name": "waste", "created_at": "1"},
		{"id": "aabbccddeeff0011", "name": "WASTE", "created_at": "50"},
		{"id": "1122334455667788", "name": "Army", "created_at": "40"},
	}
	shown, replace := Collapse(rows)
	if len(shown) != 1 || shown[0]["id"] != "1122334455667788" || shown[0]["name"] != "Army" {
		t.Fatalf("shown = %#v", shown)
	}
	if replace["aabbccddeeff0011"] != "waste" {
		t.Fatalf("replace = %#v", replace)
	}
	if _, dropWaste := replace["waste"]; dropWaste {
		t.Fatal("built-in waste must stay")
	}
}

// TestCollapsePrefersTheCapitalizedSpelling checks that two copies saved at
// the same time keep the one whose name is already capitalized.
func TestCollapsePrefersTheCapitalizedSpelling(t *testing.T) {
	rows := []map[string]string{
		{"id": "low", "name": "asimov", "created_at": "10"},
		{"id": "up", "name": "Asimov", "created_at": "10"},
	}
	shown, replace := Collapse(rows)
	if len(shown) != 1 || shown[0]["id"] != "up" || shown[0]["name"] != "Asimov" {
		t.Fatalf("shown = %#v", shown)
	}
	if replace["low"] != "up" {
		t.Fatalf("replace = %#v", replace)
	}
}
