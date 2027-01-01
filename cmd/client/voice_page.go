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
	server := c.config.ServerURL
	tplID := c.config.TemplateID
	c.mu.RUnlock()
	if lang == "" {
		lang = "fr_FR"
	}
	texts, err := json.Marshal(i18n.Dict(lang))
	if err != nil {
		http.Error(w, "ui", http.StatusInternalServerError)
		return
	}
	// The selected appearance is the same stylesheet as the main interface.
	// It is injected after the voice stylesheet so Light, Dark, and an
	// uploaded theme can recolor this page. The OS color scheme is ignored:
	// Light stays light even when the system is dark.
	css := c.templateCSS(server, tplID)
	c.noteTemplateStamp(tplID, css)
	page := strings.Replace(voicePageHTML, "__VOICE_JS__", voicePageJS, 1)
	page = strings.Replace(page, "__TEXTS__", string(texts), 1)
	page = strings.Replace(page, "__EXTRA_CSS__", css, 1)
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
:root { color-scheme: light; font-family: system-ui, sans-serif; }
html, body { height: 100%; }
body { margin: 0; background: #f4f5f7; color: #1c1c1c; display: flex; flex-direction: column; min-height: 100vh; }
.topbar { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .75rem; margin: 0; padding: .7rem 1rem; }
.topbar-actions { display: flex; flex-wrap: wrap; align-items: center; gap: .5rem; }
.voice-shell { flex: 1; display: grid; grid-template-columns: minmax(0, 1fr) minmax(18rem, 24rem); min-height: 0; }
/* Hiding the column keeps the discussion card, so a call can continue
   in chat while the other panels are out of the way. */
.voice-shell.dock-hidden .voice-dock > :not(#chat-panel) { display: none; }
/* With the other panels hidden, the discussion fills the column height. */
.voice-shell.dock-hidden .voice-dock { overflow: hidden; }
.voice-shell.dock-hidden #chat-panel,
.voice-shell.dock-hidden #chat-panel .float-body { flex: 1; min-height: 0; display: flex; flex-direction: column; }
.voice-shell.dock-hidden #chat-panel.collapsed .float-body { display: none; }
.voice-shell.dock-hidden #chat-log { flex: 1; max-height: none; min-height: 8rem; }
/* The stage stays transparent so Light, Dark, and an uploaded theme
   remain visible behind a later window share. */
.share-stage { min-width: 0; display: flex; flex-direction: column; gap: .75rem; padding: 1rem; background: transparent; color: inherit; }
.share-empty { margin: auto; max-width: 28rem; text-align: center; }
.share-empty h2 { margin: 0 0 .4rem; }
.share-videos { flex: 1; min-height: 8rem; display: grid; gap: .75rem; }
.voice-dock { overflow: auto; padding: .75rem; display: flex; flex-direction: column; gap: .75rem; background: transparent; min-height: 0; }
.float-panel { margin: 0; box-shadow: 0 8px 24px rgba(16, 20, 24, .16); }
.float-head { display: flex; align-items: center; justify-content: space-between; gap: .5rem; }
.float-head h2, .float-head h3 { margin: 0; min-width: 0; font-size: 1rem; font-weight: 650; line-height: 1.2; }
.float-head .fold { margin: 0; }
.float-count { margin-left: auto; white-space: nowrap; }
.float-panel.collapsed .float-body { display: none; }
/* Themes recolor section.card. A div.card would keep the light voice fill
   while a dark theme recolors the heading and the help line. */
.share-empty.card { margin: 0; }
@media (max-width: 48rem) {
  .voice-shell { grid-template-columns: 1fr; }
  .share-stage { min-height: 16rem; }
  .voice-dock { max-height: 48vh; }
  .voice-shell.dock-hidden .voice-dock { max-height: none; min-height: 16rem; }
}
.topbar h1 { display: flex; align-items: center; gap: .45rem; margin: 0; font-size: 1.5rem; }
/* The mark stays on screen for Light, Dark, and every uploaded theme.
   Theme CSS is injected later and may recolor the title. */
.topbar img { display: block !important; width: 2rem !important; height: 2rem !important; visibility: visible !important; opacity: 1 !important; }
.card { background: #fff; border: 1px solid #e1e4ea; border-radius: 10px; padding: 1rem; margin: 0; }
.row { display: flex; flex-wrap: wrap; gap: .5rem; align-items: center; }
label { display: block; margin: .35rem 0 .8rem; }
select, button { padding: .5rem .65rem; margin: .15rem .15rem .15rem 0; font: inherit; }
button, a.ghost { border: 1px solid #0b57d0; border-radius: 6px; background: #0b57d0; color: #fff; cursor: pointer; text-decoration: none; display: inline-block; padding: .45rem .65rem; }
a.ghost { background: #fff; color: #1c1c1c; border-color: #c5cad3; }
button.secondary, button.action-secondary { background: #fff; color: #1c1c1c; border-color: #c5cad3; }
button:disabled { opacity: .5; cursor: not-allowed; }
/* Status and member rows follow the page text color, so an uploaded theme
   that recolors the body does not leave a light strip on a dark page. */
.status { padding: .7rem .8rem; border-radius: 8px; background: color-mix(in srgb, currentColor 10%, transparent); }
.status:empty { display: none; }
/* An incoming call stays readable even if a theme recolors the page. */
.incoming { padding: .85rem 1rem; border-radius: 10px; background: #fff4d6 !important; border: 1px solid #e0b44a !important; color: #1c1c1c !important; margin: 0 0 1rem; }
/* Help and secondary lines follow the surrounding text, so a theme that
   recolors the card or the page keeps them readable. */
.meta, .muted, .help, .link { color: inherit; }
.help { margin: .2rem 0 .4rem; }
#voice-intro .status { margin: .4rem 0 0; }
ul { padding-left: 0; list-style: none; }
#room-members li, #speaking-list li { margin: .35rem 0; padding: .45rem .6rem; border-radius: 8px; background: color-mix(in srgb, currentColor 8%, transparent); }
.member { display: flex; justify-content: space-between; gap: .75rem; align-items: center; }
.speaking { font-weight: 650; background: color-mix(in srgb, currentColor 14%, transparent); }
.link { font-size: .9rem; }
.chat-log { max-height: 16rem; overflow: auto; margin: .6rem 0; padding: .4rem; border-radius: 8px; background: color-mix(in srgb, currentColor 6%, transparent); }
.chat-line { display: flex; gap: .5rem; align-items: flex-start; margin: .4rem 0; }
.chat-line .chat-body { min-width: 0; flex: 1; }
.chat-line .who { font-weight: 650; }
.chat-line .avatar { width: 2rem; height: 2rem; border-radius: 50%; display: flex; align-items: center; justify-content: center; font-size: .7rem; font-weight: 700; flex: none; object-fit: cover; background: #e7eaf0; }
.chat-line img.avatar { display: block; }
.chat-line .chat-pic { display: block; max-width: min(100%, 24rem); margin-top: .3rem; border-radius: 6px; }
#chat-form { display: flex; flex-wrap: wrap; gap: .5rem; align-items: flex-end; }
#chat-text { flex: 1 1 16rem; min-height: 2.6rem; font: inherit; padding: .45rem .6rem; }
#chat-text:disabled { opacity: .55; cursor: not-allowed; }
#audio-list audio { width: min(100%, 32rem); margin: .35rem 0; }
[hidden] { display: none !important; }
</style>
<style id="template-css">__EXTRA_CSS__</style>
</head>
<body>
<header class="topbar">
  <h1><img src="/f2f_alt.png" alt="">f2f <span data-t="voice_title"></span></h1>
  <div class="topbar-actions">
    <button type="button" id="dock-toggle" class="secondary action-button action-secondary" data-t="voice_hide_dock" aria-controls="voice-dock" aria-expanded="true"></button>
    <a class="ghost" href="/" data-t="voice_back"></a>
  </div>
</header>
<div id="incoming-banner" class="incoming" hidden>
  <p id="incoming-text"></p>
  <div class="row">
    <button type="button" id="accept-call-banner" class="action-button action-primary" data-t="voice_accept"></button>
    <button type="button" id="reject-call-banner" class="secondary action-button action-secondary" data-t="voice_reject"></button>
  </div>
</div>
<div class="voice-shell">
  <section id="share-stage" class="share-stage">
    <section class="share-empty card" id="share-empty">
      <h2 data-t="voice_share_stage"></h2>
      <p class="help" data-t="voice_share_idle"></p>
    </section>
    <div id="share-videos" class="share-videos"></div>
    <div id="audio-list"></div>
  </section>
  <aside class="voice-dock" id="voice-dock">
    <section class="card float-panel" id="voice-intro">
      <div class="float-head">
        <h2 data-t="voice_title"></h2>
        <button type="button" class="secondary action-button action-secondary fold" data-fold="voice-intro" data-t="voice_fold" aria-expanded="true"></button>
      </div>
      <div class="float-body">
        <label><span data-t="communities"></span>
          <select id="community"></select>
        </label>
        <p class="help" data-t="voice_help"></p>
        <p id="status" class="status" role="status"></p>
      </div>
    </section>

    <section class="card float-panel collapsed" id="pm-panel">
      <div class="float-head">
        <h2 data-t="voice_pm"></h2>
        <button type="button" class="secondary action-button action-secondary fold" data-fold="pm-panel" data-t="voice_unfold" aria-expanded="false"></button>
      </div>
      <div class="float-body">
        <label><span data-t="tab_pm"></span>
          <select id="peer"></select>
        </label>
        <div class="row">
          <button type="button" id="start-call" class="action-button action-primary" data-t="voice_start"></button>
          <button type="button" id="accept-call" class="secondary action-button action-secondary" data-t="voice_accept" hidden></button>
          <button type="button" id="reject-call" class="secondary action-button action-secondary" data-t="voice_reject" hidden></button>
          <button type="button" id="hangup-call" class="secondary action-button action-secondary" data-t="voice_hangup" hidden></button>
          <button type="button" id="mute-pm" class="secondary action-button action-secondary" data-t="voice_mute_pm"></button>
        </div>
        <p id="pm-status" class="meta"></p>
      </div>
    </section>

    <section class="card float-panel collapsed" id="room-panel">
      <div class="float-head">
        <h2 data-t="voice_room_call"></h2>
        <button type="button" class="secondary action-button action-secondary fold" data-fold="room-panel" data-t="voice_unfold" aria-expanded="false"></button>
      </div>
      <div class="float-body">
        <div class="row">
          <button type="button" id="join-room" class="action-button action-primary" data-t="voice_join"></button>
          <button type="button" id="leave-room" class="secondary action-button action-secondary" data-t="voice_leave" hidden></button>
          <button type="button" id="mute-room" class="secondary action-button action-secondary" data-t="voice_mute_room"></button>
        </div>
        <p id="room-status" class="meta"></p>
      </div>
    </section>

    <section class="card float-panel collapsed" id="speaking-panel">
      <div class="float-head">
        <h2 data-t="voice_room_members"></h2>
        <span id="room-count" class="float-count meta"></span>
        <button type="button" class="secondary action-button action-secondary fold" data-fold="speaking-panel" data-t="voice_unfold" aria-expanded="false"></button>
      </div>
      <div class="float-body">
        <ul id="room-members"></ul>
        <p id="speaking-empty" class="meta" data-t="voice_speaking_none"></p>
        <ul id="speaking-list"></ul>
      </div>
    </section>

    <section class="card float-panel" id="transcript-panel" hidden>
      <div class="float-head">
        <h2 data-t="voice_transcript"></h2>
        <button type="button" class="secondary action-button action-secondary fold" data-fold="transcript-panel" data-t="voice_fold" aria-expanded="true"></button>
      </div>
      <div class="float-body">
        <p class="help" data-t="voice_transcript_help"></p>
        <label><input type="checkbox" id="transcript-enable"> <span data-t="voice_transcript_enable"></span></label>
        <p id="transcript-status" class="meta"></p>
        <button type="button" id="download-transcript" class="action-button action-primary" data-t="voice_transcript_download" hidden></button>
      </div>
    </section>

    <section class="card float-panel" id="chat-panel">
      <div class="float-head">
        <h2 data-t="voice_chat"></h2>
        <button type="button" class="secondary action-button action-secondary fold" data-fold="chat-panel" data-t="voice_fold" aria-expanded="true"></button>
      </div>
      <div class="float-body">
        <p class="help" data-t="voice_chat_help"></p>
        <div class="row">
          <button type="button" id="chat-pm" class="secondary action-button action-secondary" data-t="tab_pm"></button>
          <button type="button" id="chat-room" class="secondary action-button action-secondary" data-t="tab_room"></button>
        </div>
        <div id="chat-log" class="chat-log" role="log"></div>
        <form id="chat-form">
          <textarea id="chat-text" rows="2" maxlength="4096" autocomplete="off"></textarea>
          <button type="submit" class="action-button action-primary" data-t="send"></button>
        </form>
        <p id="chat-status" class="meta"></p>
      </div>
    </section>
  </aside>
</div>
<script>
__VOICE_JS__
</script>
</body>
</html>
`
