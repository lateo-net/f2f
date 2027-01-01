package templates

import (
	"strings"
	"testing"
)

// TestBuiltinsLeadTheList checks that light, dark, and waste are offered first
// and that a server copy of the same id is not repeated.
func TestBuiltinsLeadTheList(t *testing.T) {
	list := Merge([]map[string]string{
		{"id": "dark", "name": "ancien"},
		{"id": "waste", "name": "ancien"},
		{"id": "ocean", "name": "ocean"},
	})
	if len(list) != 4 || list[0]["id"] != "light" || list[1]["id"] != "dark" || list[2]["id"] != "waste" || list[3]["id"] != "ocean" {
		t.Fatalf("list = %#v", list)
	}
	if list[1]["name"] != "dark" || list[2]["name"] != "waste" {
		t.Fatal("built-in names must stay")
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
	if !strings.Contains(b.CSS, ".reacts button.mine { color: #e8eaed; background: #1e3a5f;") {
		t.Fatal("dark theme should keep the reaction count readable")
	}
	if !strings.Contains(b.CSS, ".bot-wait { color: #e8eaed; }") || !strings.Contains(b.CSS, ".spin { border-color: #4a5260; border-top-color: #8ab4f8; }") {
		t.Fatal("dark theme should keep the assistant wait line readable")
	}
	if !strings.Contains(b.CSS, ".rich th, .rich td { border-color: #4a5260; color: #e8eaed; }") || !strings.Contains(b.CSS, ".rich th { background: #1c1e22; }") {
		t.Fatal("dark theme should keep assistant tables readable")
	}
	if !strings.Contains(b.CSS, ".rich hr, .doc hr { border-top-color: #4a5260; }") {
		t.Fatal("dark theme should keep horizontal rules visible")
	}
	if !strings.Contains(b.CSS, ".tok-k { color: #8ab4f8; }") || !strings.Contains(b.CSS, ".tok-s { color: #81c995; }") || !strings.Contains(b.CSS, ".tok-c { color: #9aa0a6; }") {
		t.Fatal("dark theme should keep code colors readable")
	}
	if !strings.Contains(b.CSS, ".wall-sync, .delivery-status, .sync-dot") || !strings.Contains(b.CSS, ".sync-dot.wait") || !strings.Contains(b.CSS, ".sync-dot.ok") || !strings.Contains(b.CSS, ".sync-dot.off") {
		t.Fatal("dark theme should share the delivery pills with the wall and the community lists")
	}
	if !strings.Contains(b.CSS, "#notice:not([hidden]) { background: #3a2412 !important; border-color: #e0a15a !important; color: #ffe8c7 !important; }") {
		t.Fatal("dark theme should keep the warning banner readable")
	}
	if strings.Contains(b.CSS, ".attention {") || !strings.Contains(b.CSS, "--bot-switch-active: #8ab4f8") {
		t.Fatal("dark theme should leave the attention mark to the page class and keep its accent")
	}
	if !strings.Contains(b.CSS, ".incoming { background: #3a3018 !important;") || !strings.Contains(b.CSS, "#room-members li, #speaking-list li { background: #1e2228; }") {
		t.Fatal("dark theme should recolor the voice page")
	}
	light, ok := Lookup("light")
	if !ok || light.CSS != "" || light.Name != "light" {
		t.Fatalf("light = %#v", light)
	}
}

// TestWasteCSSIsAccepted checks that the shipped Waste skin inlines its
// photograph and covers the same page and voice selectors as dark.
func TestWasteCSSIsAccepted(t *testing.T) {
	b, ok := Lookup("waste")
	if !ok {
		t.Fatal("waste missing")
	}
	if _, _, err := Sanitize("", b.CSS); err != nil {
		t.Fatal(err)
	}
	if len(b.CSS) > MaxTemplateSize {
		t.Fatalf("waste css is %d bytes", len(b.CSS))
	}
	if !strings.Contains(b.CSS, `url("data:image/jpeg;base64,`) || strings.Contains(b.CSS, "url(waste.jpeg)") {
		t.Fatal("waste theme should inline its photograph")
	}
	if !strings.Contains(b.CSS, "--bot-switch-active: #dcc9a8") {
		t.Fatal("waste theme should keep its accent")
	}
	if !strings.Contains(b.CSS, ".incoming { background: #242018 !important;") || !strings.Contains(b.CSS, "#room-members li, #speaking-list li { background: #121614; }") {
		t.Fatal("waste theme should recolor the voice page")
	}
	if !strings.Contains(b.CSS, ".share-stage, .voice-dock { background: transparent; }") {
		t.Fatal("waste theme should leave the voice stage transparent")
	}
	if !strings.Contains(b.CSS, "#notice:not([hidden])") || !strings.Contains(b.CSS, ".sync-dot.wait") {
		t.Fatal("waste theme should keep notices and status dots readable")
	}
	if ValidTemplateID("waste") || ValidTemplateID("light") || ValidTemplateID("dark") {
		t.Fatal("built-in ids are not uploads")
	}
	if !ReservedName("WASTE") || !ReservedName("Light") || ReservedName("Army") {
		t.Fatal("shipped names should be reserved")
	}
}
