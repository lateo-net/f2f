package templates

import (
	_ "embed"
	"encoding/base64"
	"strings"
)

//go:embed waste.css
var wasteCSSFile string

//go:embed waste.jpeg
var wasteJPEG []byte

// wasteCSS is the shipped Waste stylesheet. The photograph is inlined as a
// data URL because the sanitizer refuses a file name or a remote address.
var wasteCSS string

func init() {
	wasteCSS = strings.ReplaceAll(wasteCSSFile, "url(waste.jpeg)", `url("data:image/jpeg;base64,`+base64.StdEncoding.EncodeToString(wasteJPEG)+`")`)
}

// Builtin is an appearance shipped with f2f.
// light is the page as written in the client. dark and waste add a stylesheet
// on top of that page.
type Builtin struct {
	ID   string
	Name string
	CSS  string
}

// Builtins returns light, then dark, then waste. light has no extra CSS: it is the
// client's own stylesheet. dark and waste override the same colors.
func Builtins() []Builtin {
	return []Builtin{
		{ID: "light", Name: "light"},
		{ID: "dark", Name: "dark", CSS: darkCSS},
		{ID: "waste", Name: "waste", CSS: wasteCSS},
	}
}

// Lookup returns a built-in appearance by id.
func Lookup(id string) (Builtin, bool) {
	for _, b := range Builtins() {
		if b.ID == id {
			return b, true
		}
	}
	return Builtin{}, false
}

// IsBuiltin reports whether id is a shipped appearance.
func IsBuiltin(id string) bool {
	_, ok := Lookup(id)
	return ok
}

// BuiltinIDForName returns the shipped id whose capitalized name matches name.
func BuiltinIDForName(name string) (string, bool) {
	label := CapitalizeName(name)
	if label == "" {
		return "", false
	}
	for _, b := range Builtins() {
		if CapitalizeName(b.Name) == label {
			return b.ID, true
		}
	}
	return "", false
}

// ReservedName reports whether name is already used by a shipped appearance.
func ReservedName(name string) bool {
	_, ok := BuiltinIDForName(name)
	return ok
}

// Merge puts the built-in appearances first, then the other templates
// from the server, without duplicating an id.
func Merge(remote []map[string]string) []map[string]string {
	out := make([]map[string]string, 0, len(remote)+len(Builtins()))
	seen := map[string]bool{}
	for _, b := range Builtins() {
		out = append(out, map[string]string{
			"id": b.ID, "name": b.Name, "author": "f2f", "preferred_lang": "",
		})
		seen[b.ID] = true
	}
	for _, t := range remote {
		id := t["id"]
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, t)
	}
	return out
}

// darkCSS is a small override of the client page. It stays free of
// imports, expressions and URLs so the template sanitizer accepts it.
const darkCSS = `
:root { color-scheme: dark; }
:root { --bot-switch-active: #8ab4f8; }
body { background: #1c1e22; color: #e8eaed; }
h1, h2, h3, label, strong { color: #e8eaed; }
.help, .meta, .person small, .post .who time, .msg .who time { color: #b8c0cc; }
.msg .who, .post .who { background: #1e2228; color: #e8eaed; border-color: #4a5260; }
a, .rich a, .browser li button { color: #8ab4f8; }
#notice:not([hidden]) { background: #3a2412 !important; border-color: #e0a15a !important; color: #ffe8c7 !important; }
#notice.notice-ok:not([hidden]) { background: #163326 !important; border-color: #81c995 !important; color: #e8eaed !important; }
#notice.notice-info:not([hidden]) { background: #1e3a5f !important; border-color: #8ab4f8 !important; color: #e8eaed !important; }
.banner.ok { background: #163326; border-color: #2d6a4f; color: #e8eaed; }
.banner.bad { background: #3b1d1d; border-color: #8a3a3a; color: #e8eaed; }
.banner.wait { background: #3a3018; border-color: #8a7040; color: #e8eaed; }
#ctx-bar { background: #262a31; color: #e8eaed; border-color: #3a404a; }
button.info { background: #2a2e35; color: #e8eaed; border-color: #5c6570; }
nav.tabs button { background: #2a2e35; color: #e8eaed; border-color: #3a404a; }
nav.tabs button[aria-selected="true"] { background: #8ab4f8; color: #102033; border-color: #8ab4f8; }
section.card, .dropdown, .chat, .thread, .composer, .preview { background: #262a31; color: #e8eaed; border-color: #3a404a; }
.people, .browser, .preview { background: #1e2228; }
input, select, textarea, .fake-field { background: #1c1e22; color: #e8eaed; border: 1px solid #3a404a; }
.fake-field { color: #9aa0a6; }
button.ghost, a.ghost, button.pick, .person { background: #2a2e35; color: #e8eaed; border-color: #4a5260; }
/* Shared action button variants. */
.action-button.action-secondary { background: #2a2e35; color: #e8eaed; border-color: #4a5260; }
.action-button.action-primary { background: #0b57d0; color: #fff; border-color: #0b57d0; }
.action-button.action-danger { background: #b91c1c; color: #fff; border-color: #b91c1c; }
.action-button.action-report { background: #c2410c; color: #fff; border-color: #c2410c; }
.reacts button { color: #e8eaed; background: #2a2e35; border-color: #4a5260; }
.reacts button.mine { color: #e8eaed; background: #1e3a5f; border-color: #8ab4f8; }
button.avatar-pick.mine { border-color: #8ab4f8; }
button.avatar-pick img { background: #1e2228; }
#avatar-hover { border-color: #4a5260; background: #1e2228; }
.person.active { background: #1e3a5f; }
.person.active button.pick { background: #1e3a5f; }
.bot-model-toggle { --switch-track: #5c6570; --switch-active: #8ab4f8; --switch-knob: #1c1e22; }
.bot-model-toggle:hover { background: rgba(138, 180, 248, .12); }
.llm { color: #b8c0cc; }
.llm i { background: #6b7280; }
.llm.on, .llm.on i { color: #81c995; background: #81c995; }
.llm.on { background: transparent; }
.incompat { color: #f0b27a; }
.incompat i { background: #e67e22; }
.incompat.dirty { color: #c5cde0; }
.incompat.dirty i { background: #9aa6c2; }
.bot-wait { color: #e8eaed; }
.spin { border-color: #4a5260; border-top-color: #8ab4f8; }
.wall-sync, .delivery-status, .sync-dot { background: #6b7280; }
.wall-sync.ok, .delivery-status.ok, .sync-dot.ok { background: #81c995; }
.wall-sync.wait, .delivery-status.wait, .sync-dot.wait { background: #fdd663; }
.wall-sync.off, .delivery-status.off, .sync-dot.off { background: #f28b82; }
#cmd-pop { background: #262a31; color: #e8eaed; border-color: #4a5260; }
#cmd-pop button.on { background: #1e3a5f; }
#cmd-pop span { color: #b8c0cc; }
.terms-card { background: #262a31; color: #e8eaed; }
#terms-box, #reports-box, #exposure-box { background: rgba(0, 0, 0, .55); }
#exposure-list li.high { border-left-color: #f28b82; }
#exposure-list li.moderate { border-left-color: #fdd663; }
#exposure-list li.low { border-left-color: #9aa0a6; }
.bar { background: #3a404a; }
.rich pre.code, .rich code, .msg-img { background: #1c1e22; color: #e8eaed; }
.tok-k { color: #8ab4f8; }
.tok-s { color: #81c995; }
.tok-n { color: #fdd663; }
.tok-c { color: #9aa0a6; }
.tok-t { color: #f28b82; }
.rich blockquote { border-color: #5c6570; color: #c5ccd6; }
.rich th, .rich td { border-color: #4a5260; color: #e8eaed; }
.rich th { background: #1c1e22; }
.rich hr, .doc hr { border-top-color: #4a5260; }
.spoiler { background: #0e0f11; }
.spoiler.open { background: #2a2e35; color: #e8eaed; }
fieldset.soon { border-color: #5c6570; }
.status { background: #1e3a5f; color: #e8eaed; }
.incoming { background: #3a3018 !important; border-color: #8a7040 !important; color: #e8eaed !important; }
#room-members li, #speaking-list li { background: #1e2228; }
.speaking { background: #1e3a5f; color: #8ab4f8; }
.link, .muted { color: #b8c0cc; }
button.secondary { background: #2a2e35; color: #e8eaed; border-color: #4a5260; }
.chat-log { background: #1e2228; }
#chat-text { background: #1c1e22; color: #e8eaed; border: 1px solid #3a404a; }
.share-stage, .voice-dock { background: transparent; }
`
