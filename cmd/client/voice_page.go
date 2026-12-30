package main

import (
	"encoding/json"
	"net/http"
	"strings"

	"f2f/internal/i18n"
)

// renderVoicePage serves the standalone browser voice controller. The page is
// embedded in the client and receives only translated static text; all peer
// data comes from authenticated local API calls.
func (c *Client) renderVoicePage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	c.mu.RLock()
	lang := c.config.Language
	c.mu.RUnlock()
	if lang == "" {
		lang = "fr_FR"
	}
	texts, err := json.Marshal(i18n.Dict(lang))
	if err != nil {
		http.Error(w, "ui", http.StatusInternalServerError)
		return
	}
	page := strings.Replace(voicePageHTML, "__VOICE_JS__", voicePageJS, 1)
	page = strings.Replace(page, "__TEXTS__", string(texts), 1)
	htmlLang := "fr"
	if lang == "en_US" {
		htmlLang = "en"
	}
	page = strings.Replace(page, "<html lang=\"fr\">", "<html lang=\""+htmlLang+"\">", 1)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(page))
}

// voicePageHTML is the standalone voice controller shell. The script is kept
// in voicePageJS so the signaling state machine can be reviewed independently.
const voicePageHTML = `<!DOCTYPE html>
<html lang="fr">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>f2f — Vocal</title>
<link rel="icon" href="/f2f_alt.png" type="image/png">
<style>
:root { color-scheme: light dark; font-family: system-ui, sans-serif; }
body { max-width: 960px; margin: 1.2rem auto 3rem; padding: 0 1rem; background: #f4f5f7; color: #1c1c1c; }
.topbar { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .75rem; margin-bottom: 1rem; }
.topbar h1 { display: flex; align-items: center; gap: .45rem; margin: 0; font-size: 1.5rem; }
.topbar img { width: 2rem; height: 2rem; }
.card { background: #fff; border: 1px solid #e1e4ea; border-radius: 10px; padding: 1rem; margin: 0 0 1rem; }
.row { display: flex; flex-wrap: wrap; gap: .5rem; align-items: center; }
label { display: block; margin: .35rem 0 .8rem; }
select, button { padding: .5rem .65rem; margin: .15rem .15rem .15rem 0; font: inherit; }
button, a.ghost { border: 1px solid #0b57d0; border-radius: 6px; background: #0b57d0; color: #fff; cursor: pointer; text-decoration: none; display: inline-block; padding: .45rem .65rem; }
a.ghost { background: #fff; color: #1c1c1c; border-color: #c5cad3; }
button.secondary { background: #fff; color: #1c1c1c; border-color: #c5cad3; }
button:disabled { opacity: .5; cursor: not-allowed; }
.status { padding: .7rem .8rem; border-radius: 8px; background: #eef4ff; }
.meta, .muted { color: #5c6570; }
ul { padding-left: 1.2rem; }
li { margin: .35rem 0; }
.speaking { color: #0b57d0; font-weight: 650; }
#audio-list audio { width: min(100%, 32rem); margin: .35rem 0; }
[hidden] { display: none !important; }
@media (prefers-color-scheme: dark) {
  body { background: #17191d; color: #e7eaf0; }
  .card { background: #22262d; border-color: #3a414d; }
  .status { background: #243554; }
  .meta, .muted { color: #b4bcc8; }
  a.ghost, button.secondary { background: #22262d; color: #e7eaf0; border-color: #596273; }
}
</style>
</head>
<body>
<header class="topbar">
  <h1><img src="/f2f_alt.png" alt="">f2f <span data-t="voice_title"></span></h1>
  <a class="ghost" href="/" data-t="voice_back"></a>
</header>
<main>
  <label><span data-t="communities"></span>
    <select id="community"></select>
  </label>
  <p id="status" class="status" role="status"></p>

  <section class="card" id="pm-panel">
    <h2 data-t="voice_pm"></h2>
    <label><span data-t="tab_pm"></span>
      <select id="peer"></select>
    </label>
    <div class="row">
      <button type="button" id="start-call" data-t="voice_start"></button>
      <button type="button" id="accept-call" class="secondary" data-t="voice_accept" hidden></button>
      <button type="button" id="reject-call" class="secondary" data-t="voice_reject" hidden></button>
      <button type="button" id="hangup-call" class="secondary" data-t="voice_hangup" hidden></button>
      <button type="button" id="mute-pm" class="secondary" data-t="voice_mute_pm"></button>
    </div>
    <p id="pm-status" class="meta"></p>
  </section>

  <section class="card" id="room-panel">
    <h2 data-t="voice_room_call"></h2>
    <div class="row">
      <button type="button" id="join-room" data-t="voice_join"></button>
      <button type="button" id="leave-room" class="secondary" data-t="voice_leave" hidden></button>
      <button type="button" id="mute-room" class="secondary" data-t="voice_mute_room"></button>
    </div>
    <p id="room-status" class="meta"></p>
    <h3 data-t="voice_room_members"></h3>
    <ul id="room-members"></ul>
  </section>

  <section class="card">
    <h2 data-t="voice_speaking_title"></h2>
    <ul id="speaking-list"></ul>
  </section>
  <div id="audio-list"></div>
</main>
<script>
__VOICE_JS__
</script>
</body>
</html>
`
