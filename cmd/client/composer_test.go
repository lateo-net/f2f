package main

import (
	"strings"
	"testing"
)

// TestChatImageFormatsAndEmoticons checks the file picker and the emoticon control.
func TestChatImageFormatsAndEmoticons(t *testing.T) {
	if strings.Contains(homePage, "image/gif") {
		t.Fatal("gif is still offered")
	}
	for _, id := range []string{"pm-file", "room-file", "wall-file"} {
		if !strings.Contains(homePage, `id="`+id+`" accept="image/jpeg,image/png" hidden`) {
			t.Fatalf("%s should stay hidden and accept only jpeg and png", id)
		}
	}
	if strings.Contains(homePage, "wallFile.hidden") {
		t.Fatal("the wall file input must stay hidden; the styled button opens it")
	}
	if strings.Count(homePage, `class="ghost emoji-open"`) != 3 {
		t.Fatal("want an emoticon button on private chat, the room, and the wall")
	}
	if !strings.Contains(homePage, `id="emoji-pop"`) || !strings.Contains(homePage, "function applyEmoticons") {
		t.Fatal("emoticon panel or replacement is missing")
	}
	if !strings.Contains(homePage, "lol:") || !strings.Contains(homePage, ":([a-z0-9_]+):") {
		t.Fatal("shortcode :lol: is not recognized")
	}
	if !strings.Contains(homePage, `id="cmd-pop"`) || !strings.Contains(homePage, "function slashChoices") {
		t.Fatal("slash suggestions are missing")
	}
	if !strings.Contains(homePage, "['form-pm', 'form-room']") || strings.Contains(homePage, "['form-pm', 'form-room', 'form-wall']") {
		t.Fatal("slash suggestions should cover the two chats only")
	}
	if !strings.Contains(homePage, "cmd_claim") || !strings.Contains(homePage, "if (!mod)") {
		t.Fatal("claim should be offered only when this peer is not the moderator")
	}
}

// TestRemoveImageStaysHiddenUntilPrepared checks that the remove control
// is not shown before an image is ready. button.ghost sets display, so the
// hidden attribute needs a stronger rule or the button stays visible.
func TestRemoveImageStaysHiddenUntilPrepared(t *testing.T) {
	if !strings.Contains(homePage, `[hidden] { display: none !important; }`) {
		t.Fatal("hidden must override button.ghost display")
	}
	for _, id := range []string{"pm-image-clear", "room-image-clear", "wall-image-clear"} {
		if !strings.Contains(homePage, `id="`+id+`" data-t="remove_image" hidden`) {
			t.Fatalf("%s should start hidden", id)
		}
	}
}

// TestChatAndWallComposersDropBrowserHistory checks that the message fields
// cannot be stored by the browser, even when form history is enabled.
// A name or an id is the key browsers file previous values under.
func TestChatAndWallComposersDropBrowserHistory(t *testing.T) {
	for _, id := range []string{"form-pm", "form-room", "form-wall"} {
		marker := `id="` + id + `"`
		i := strings.Index(homePage, marker)
		if i < 0 {
			t.Fatalf("missing %s", id)
		}
		start := strings.LastIndex(homePage[:i], "<form")
		endRel := strings.Index(homePage[i:], "</form>")
		if start < 0 || endRel < 0 {
			t.Fatalf("%s form bounds", id)
		}
		form := homePage[start : i+endRel]
		if !strings.Contains(form, `autocomplete="off"`) {
			t.Fatalf("%s should opt out of form history", id)
		}
		if strings.Contains(form, `name=`) {
			t.Fatalf("%s still names a field the browser can store:\n%s", id, form)
		}
		if !strings.Contains(form, `class="composer-text"`) {
			t.Fatalf("%s has no composer field", id)
		}
	}
}
