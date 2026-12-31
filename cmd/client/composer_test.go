package main

import (
	"strings"
	"testing"
)

// TestDeliveryUsesColorPills checks that a chat delivery state reuses the wall pills.
// Pending is the amber wait pill, delivered is green, and expired is red.
func TestDeliveryUsesColorPills(t *testing.T) {
	if !strings.Contains(homePage, "function deliveryMark") || !strings.Contains(homePage, "deliveryMark(m.delivery_status)") {
		t.Fatal("chat delivery should render a pill")
	}
	if !strings.Contains(homePage, "status === 'pending'") || !strings.Contains(homePage, "st = 'wait'") {
		t.Fatal("a pending delivery should use the amber pill")
	}
	if !strings.Contains(homePage, "status === 'delivered'") || !strings.Contains(homePage, "st = 'ok'") {
		t.Fatal("a delivered message should use the green pill")
	}
	if !strings.Contains(homePage, "status === 'expired'") || !strings.Contains(homePage, "st = 'off'") {
		t.Fatal("an expired delivery should use the red pill")
	}
	if strings.Contains(homePage, `class="delivery-status">' + esc`) {
		t.Fatal("delivery state should not be a text label")
	}
	if !strings.Contains(homePage, ".wall-sync, .delivery-status") || !strings.Contains(homePage, ".delivery-status.wait") || !strings.Contains(homePage, ".delivery-status.ok") || !strings.Contains(homePage, ".delivery-status.off") {
		t.Fatal("delivery pills should share the wall sync colors")
	}
}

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
	if !strings.Contains(homePage, "cmd_clear") || !strings.Contains(homePage, "t === '/clear'") || !strings.Contains(homePage, "if (!clearing) showBotWait") {
		t.Fatal("/clear should be offered and should not show the wait line")
	}
	if !strings.Contains(homePage, "cmd_info_api") || !strings.Contains(homePage, "['/info api', 'cmd_info_api']") {
		t.Fatal("/info api should be offered as a slash command")
	}
	if !strings.Contains(homePage, "var wallBusy") || !strings.Contains(homePage, "wall_blocked") || !strings.Contains(homePage, "wall_review_down") || !strings.Contains(homePage, "body === 'warn'") || !strings.Contains(homePage, `id="wall-sync"`) {
		t.Fatal("wall review should lock the button and map the server tokens")
	}
	if !strings.Contains(homePage, "e.message === 'context'") || !strings.Contains(homePage, "T.bot_context_kept") {
		t.Fatal("/clear should say when the model context was not reset")
	}
}

// TestBotWaitLocksTheComposer checks that a bot request shows a wait line
// and that the same composer cannot send again until that request ends.
func TestBotWaitLocksTheComposer(t *testing.T) {
	if strings.Count(homePage, `class="bot-wait" hidden`) != 2 {
		t.Fatal("want a wait line on private chat and the room")
	}
	if !strings.Contains(homePage, `id="wall-wait"`) || !strings.Contains(homePage, "if (state && state.ollama) showWallWait(true)") {
		t.Fatal("the wall wait line should show only when the model will review the post")
	}
	if !strings.Contains(homePage, "#form-pm .bot-wait, #form-room .bot-wait") {
		t.Fatal("the chat wait lines must not hide the wall one")
	}
	if !strings.Contains(homePage, "var botBusy = false") || !strings.Contains(homePage, "if (botBusy && (toBot || form === botForm))") {
		t.Fatal("a second bot message must wait for the first")
	}
	if !strings.Contains(homePage, "function showBotWait") || !strings.Contains(homePage, "!state.ollama") {
		t.Fatal("the wait line should show only while Ollama is configured")
	}
	if !strings.Contains(homePage, "postFormJSON(form, '/send'") {
		t.Fatal("ordinary messages must still use /send through the pending-form helper")
	}
	if !strings.Contains(homePage, "function releaseBot") {
		t.Fatal("the lock must be released when the request ends")
	}
	if !strings.Contains(homePage, "function keepComposerFocus") || strings.Contains(homePage, "field.disabled = true") {
		t.Fatal("sending must leave the caret in the message field")
	}
	if strings.Count(homePage, "keepComposerFocus(") < 4 {
		t.Fatal("chat sends should restore the caret")
	}
	wallAt := strings.Index(homePage, "document.getElementById('form-wall').addEventListener('submit'")
	wallEnd := strings.Index(homePage[wallAt:], "document.getElementById('wall-older')")
	if wallAt < 0 || wallEnd < 0 || strings.Contains(homePage[wallAt:wallAt+wallEnd], "keepComposerFocus") {
		t.Fatal("the wall is not a chat")
	}
}

// TestBotReplyIsFormatted checks that a bot message uses the rich renderer
// and that other people's messages stay plain text.
func TestBotReplyIsFormatted(t *testing.T) {
	if strings.Contains(homePage, "renderMessage(m.text, true)") || strings.Contains(homePage, "m.from === 'bot'\n      ?") {
		t.Fatal("formatting should not be limited to the assistant")
	}
	if !strings.Contains(homePage, `class="text rich">' + renderChatBody(m.text)`) || !strings.Contains(homePage, "function renderWallBody") || !strings.Contains(homePage, "return renderChatBody(raw)") {
		t.Fatal("chats and the wall should share one formatted renderer")
	}
	if !strings.Contains(homePage, `data-copy="msg"`) || !strings.Contains(homePage, `data-copy="code"`) || !strings.Contains(homePage, "function chatCopySource") {
		t.Fatal("chat messages and code blocks should have a copy button")
	}
	if !strings.Contains(homePage, "T.copy_msg") || !strings.Contains(homePage, "T.copy_code") || !strings.Contains(homePage, "T.copied") || !strings.Contains(homePage, "T.copy_failed") {
		t.Fatal("copy buttons should use locale strings")
	}
	if !strings.Contains(homePage, "function highlightCode") || !strings.Contains(homePage, "var codeColorCap = 16000") || !strings.Contains(homePage, "code.textContent") {
		t.Fatal("fenced code should be colored without changing the copied text")
	}
	if !strings.Contains(homePage, ".tok-k") || !strings.Contains(homePage, ".tok-s") || !strings.Contains(homePage, ".tok-c") || !strings.Contains(homePage, "'tok-k'") {
		t.Fatal("code colors need token classes")
	}
	if !strings.Contains(homePage, `class="text rich"`) || !strings.Contains(homePage, ".msg .text.rich") || !strings.Contains(homePage, "white-space: normal;") {
		t.Fatal("formatted replies need the rich text rules")
	}
	if !strings.Contains(homePage, "function isHeading") || !strings.Contains(homePage, "function isRule") || !strings.Contains(homePage, "function isEqualsLine") || !strings.Contains(homePage, "<hr>") {
		t.Fatal("a line of dashes or equals signs should become a horizontal rule")
	}
	if !strings.Contains(homePage, "'<h1>' + prev.slice(3, -4) + '</h1>'") {
		t.Fatal("an equals line under a paragraph should make a level-1 title")
	}
	if !strings.Contains(homePage, ".rich hr, .doc hr") {
		t.Fatal("the rule should be visible in messages and in the guides")
	}
	if !strings.Contains(homePage, "function isTableStart") || !strings.Contains(homePage, "<table>") || !strings.Contains(homePage, ".rich table") {
		t.Fatal("pipe tables should render in chats and on the wall")
	}
	if strings.Contains(homePage, "if (!headings) return false") {
		t.Fatal("tables and titles should not be reserved to the assistant")
	}
	if !strings.Contains(homePage, `data-fmt="table"`) || !strings.Contains(homePage, "function insertTable") || !strings.Contains(homePage, "case 'table': insertTable(el)") {
		t.Fatal("the wall format bar should insert a markdown table")
	}
	if !strings.Contains(homePage, "var maxRows = 20") || !strings.Contains(homePage, "var maxCols = 8") {
		t.Fatal("a pasted table should stay within a small row and column cap")
	}
	br := strings.Index(homePage, `&lt;br\s*\/?&gt;`)
	restore := strings.Index(homePage, `saved[Number(i)]`)
	if br < 0 || restore < 0 || br > restore {
		t.Fatal("a literal br should become a line break, and one inside code should stay text")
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
