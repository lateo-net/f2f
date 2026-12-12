package templates

import "testing"

// TestBuiltinsLeadTheList checks that light and dark are offered first
// and that a server copy of the same id is not repeated.
func TestBuiltinsLeadTheList(t *testing.T) {
	list := Merge([]map[string]string{
		{"id": "dark", "name": "ancien"},
		{"id": "ocean", "name": "ocean"},
	})
	if len(list) != 3 || list[0]["id"] != "light" || list[1]["id"] != "dark" || list[2]["id"] != "ocean" {
		t.Fatalf("list = %#v", list)
	}
	if list[1]["name"] != "dark" {
		t.Fatal("built-in dark must keep its name")
	}
}

// TestDarkCSSIsAccepted checks that the shipped dark skin passes the sanitizer.
func TestDarkCSSIsAccepted(t *testing.T) {
	b, ok := Lookup("dark")
	if !ok {
		t.Fatal("dark missing")
	}
	if _, _, err := Sanitize("", b.CSS); err != nil {
		t.Fatal(err)
	}
	light, ok := Lookup("light")
	if !ok || light.CSS != "" || light.Name != "light" {
		t.Fatalf("light = %#v", light)
	}
}
