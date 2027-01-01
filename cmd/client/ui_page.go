package main

// homeCSS is the page stylesheet. It stays before #template-css so a
// theme cannot hide the mark or the notice banner.
const homeCSS = `<!DOCTYPE html>
<html lang="fr">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>f2f</title>
<link rel="icon" href="/f2f_alt.png" type="image/png">
<style>
:root { color-scheme: light; --attention: var(--bot-switch-active, #0b57d0); }
body { font-family: system-ui, "Apple Color Emoji", "Segoe UI Emoji", "Noto Color Emoji", sans-serif; max-width: 1080px; margin: 1.2rem auto 3rem; padding: 0 1rem; background: #f4f5f7; color: #1c1c1c; }
body.chat-view { margin-bottom: 1rem; }
h1 { margin-bottom: .2rem; }
.topbar { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .35rem .75rem; margin-bottom: .2rem; }
/* The mark is part of the page. Theme CSS is injected later and can recolor
   the title, but this rule keeps the picture on screen for light, dark, and
   every uploaded stylesheet. */
/* 1.65em is the heading's own font size, a little taller than the letters.
   The negative margin uses the page's top gap so the row does not drop. */
.topbar h1.brand { display: flex; align-items: center; gap: .4em; margin: -.8rem 0 0; line-height: 1; }
.topbar h1.brand img { display: block !important; width: 1.65em !important; height: 1.65em !important; flex: none; border-radius: .35em; object-fit: contain; visibility: visible !important; opacity: 1 !important; }
.topbar-actions { display: flex; flex-wrap: wrap; align-items: center; justify-content: flex-end; }
.topbar-user, .topbar-admin, .topbar-voice { display: flex; flex-wrap: wrap; align-items: center; gap: .35rem; }
/* A group with no visible button must not shift Conditions. */
.topbar-user:not(:has(button:not([hidden]))),
.topbar-admin:not(:has(button:not([hidden]))) { display: none; }
.topbar-admin:has(button:not([hidden])) { margin-right: .75rem; }
/* Voice stays its own zone, apart from Documentation and Conditions. */
.topbar-voice { margin-right: .75rem; }
#terms-open, #reports-open, #exposure-open, #docs-link, #voice-link { flex: none; margin: 0; }
#terms-box, #reports-box, #exposure-box { position: fixed; inset: 0; z-index: 90; background: rgba(28, 28, 28, .45); display: flex; align-items: center; justify-content: center; padding: 1rem; }
.terms-card { background: #fff; color: #1c1c1c; width: min(100%, 40rem); max-height: min(80vh, 36rem); overflow: auto; border-radius: 10px; padding: 1rem 1.1rem; box-sizing: border-box; }
/* The report list scrolls. The cross stays in the header, so closing does not
   require reaching the bottom of a long list. */
#reports-box .terms-card, #exposure-box .terms-card { display: flex; flex-direction: column; overflow: hidden; padding: 0; }
#reports-box .dialog-bar, #exposure-box .dialog-bar { display: flex; align-items: center; justify-content: space-between; gap: .75rem; flex: none; padding: .85rem 1rem .7rem; border-bottom: 1px solid color-mix(in srgb, currentColor 16%, transparent); }
#reports-box .dialog-bar h2, #exposure-box .dialog-bar h2 { margin: 0; }
#reports-box .dialog-x, #exposure-box .dialog-x { flex: none; width: 2rem; height: 2rem; margin: 0; padding: 0; display: inline-flex; align-items: center; justify-content: center; font-size: 1.35rem; line-height: 1; background: transparent; color: inherit; border-color: color-mix(in srgb, currentColor 35%, transparent); }
#exposure-list { word-break: break-word; margin: 0; overflow: auto; min-height: 0; flex: 1 1 auto; padding: .35rem 1.1rem .9rem; }
#exposure-list h3 { font-size: 1rem; margin: .85rem 0 .35rem; }
#exposure-list h3:first-child { margin-top: .2rem; }
#exposure-list ul { margin: 0; padding: 0; list-style: none; }
#exposure-list li { border-left: .25rem solid #c5ceda; padding: .35rem .6rem; margin: .35rem 0; }
#exposure-list li.high { border-left-color: #b42318; }
#exposure-list li.moderate { border-left-color: #b54708; }
#exposure-list li.low { border-left-color: #667085; }
#terms-text { white-space: pre-wrap; word-break: break-word; margin: .4rem 0 .8rem; }
#reports-list { word-break: break-word; margin: 0; overflow: auto; min-height: 0; flex: 1 1 auto; padding: .35rem 1.1rem .9rem; }
#reports-list h3 { font-size: 1rem; margin: .85rem 0 .15rem; }
#reports-list h3:first-child { margin-top: .2rem; }
#reports-list h4 { font-size: .92rem; margin: .45rem 0 .05rem; font-weight: 650; }
#reports-list details { border-top: 1px solid color-mix(in srgb, currentColor 18%, transparent); padding: .35rem 0 .5rem; }
#reports-list summary { cursor: pointer; }
#reports-list summary .report-head { display: inline-flex; gap: .55rem; align-items: center; vertical-align: middle; }
#reports-list summary .avatar { width: 1.7rem; height: 1.7rem; font-size: .65rem; }
#reports-list .report-body { margin: .45rem 0 0 1.35rem; }
#reports-list .poster { display: flex; align-items: center; gap: .55rem; margin: 0 0 .45rem; font-weight: 650; }
#reports-list .poster .avatar { width: 1.7rem; height: 1.7rem; font-size: .65rem; }
#reports-list .poster.unknown { font-weight: 450; }
#reports-list .skin-name { margin: .2rem 0 .45rem; font-weight: 650; }
#reports-list .skin-swatch { position: relative; margin: .2rem 0 .45rem; border-radius: 8px; overflow: hidden; }
#reports-list .skin-swatch img { display: block; width: 100%; height: auto; }
#reports-list .skin-swatch span { position: absolute; left: .7rem; right: .7rem; bottom: .55rem; font-weight: 650; text-shadow: 0 1px 2px rgba(0, 0, 0, .65); }
#reports-list .skin-swatch.plain { min-height: 6rem; aspect-ratio: 16 / 9; display: flex; align-items: flex-end; padding: .55rem .7rem; }
#reports-list .skin-swatch.plain span { position: static; }
h2 { margin: 0 0 .4rem; font-size: 1.15rem; }
.help { color: #333; line-height: 1.45; margin: .3rem 0 .8rem; }
#git-status { white-space: pre-line; }
.banner { padding: .8rem 1rem; border-radius: 8px; margin: .8rem 0 1rem; }
/* Equal columns while they fit: two visible cells are half and half, three share the row.
   A cell stops shrinking at 14rem, then the next one wraps. Long wording is cut with an ellipsis;
   hovering it shows the full text.
   Every cell has the same height. The community menu does not stretch the banners:
   the select's own margin is cleared, and the row does not stretch its children. */
.status-row { display: flex; flex-wrap: wrap; align-items: center; gap: .5rem; margin: .35rem 0 .8rem; }
.status-row > .banner, .status-row > #ctx-bar { flex: 1 1 0; min-width: min(100%, 14rem); height: 2.6rem; margin: 0; box-sizing: border-box; }
.status-row > .banner { display: flex; align-items: center; gap: .35rem; padding: .45rem .7rem; }
.status-row .banner strong, #index-status-text { flex: 1 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.status-row .info, .status-row .action-button { flex: none; margin-top: 0; margin-bottom: 0; }
#ctx-bar { display: flex; align-items: center; padding: .45rem .7rem; border: 1px solid #e1e4ea; border-radius: 8px; background: #fff; }
#ctx-bar label { display: flex; align-items: center; gap: .45rem; margin: 0; min-width: 0; width: 100%; }
#ctx-bar label > span { flex: none; }
#ctx-community { flex: 1 1 auto; min-width: 0; max-width: 100%; height: 1.7rem; margin: 0; padding: 0 .45rem; }
.banner.ok { background: #e7f6ec; border: 1px solid #b7dfc4; }
.banner.bad { background: #fdecea; border: 1px solid #f3c0bc; }
.banner.wait { background: #fff8e8; border: 1px solid #ead7a1; }
.banner strong { margin-right: .35rem; }
button.info { position: relative; width: 1.25rem; height: 1.25rem; padding: 0; margin: 0 .15rem; border-radius: 50%; border: 1px solid #9aa3b2; background: #f4f6f8; color: #333; font-size: .75rem; line-height: 1.15rem; vertical-align: middle; cursor: help; }
/* Fixed so a bubble is not clipped by .chat (overflow hidden) or the viewport edge. */
#tip { position: fixed; z-index: 80; box-sizing: border-box; max-width: min(22rem, calc(100vw - 16px)); margin: 0; padding: .6rem .75rem; background: #1c1c1c; color: #f4f5f7; border: 1px solid #d7dbe3; border-radius: 8px; font-size: .85rem; font-weight: 400; line-height: 1.45; text-align: left; white-space: pre-wrap; overflow-wrap: break-word; overflow: auto; box-shadow: 0 8px 24px rgba(0,0,0,.28); }
nav.tabs { display: flex; flex-wrap: wrap; gap: .4rem; margin-bottom: .35rem; }
nav.tabs button { background: #e6e8ec; color: #1c1c1c; border: 1px solid #d0d4dc; border-radius: 999px; padding: .45rem .9rem; cursor: pointer; }
nav.tabs button[aria-selected="true"] { background: #0b57d0; color: white; border-color: #0b57d0; }
section.card { background: white; border: 1px solid #e1e4ea; border-radius: 10px; padding: 1rem 1.1rem; margin: 0 0 .9rem; }
label { display: block; margin: .35rem 0; }
.template-choice { display: flex; flex-wrap: wrap; align-items: center; gap: .35rem .5rem; }
.template-choice > label { display: flex; flex-wrap: wrap; align-items: center; gap: .35rem .5rem; margin: 0; width: auto; }
.template-choice select { margin: 0; }
#template-history { cursor: help; border-bottom: 1px dotted currentColor; }
input, select, button { padding: .4rem .6rem; margin: .15rem .15rem .15rem 0; font: inherit; }
/* Example path on the disabled backup row. A span, not an input: a locked input can
   still show a value the browser restored, which would hide the local path. */
.fake-field { display: inline-block; box-sizing: border-box; max-width: 100%; padding: .4rem .6rem; margin: .15rem .15rem .15rem 0; border: 1px solid #c5cad3; border-radius: 6px; background: #fff; color: #6b7280; vertical-align: middle; }
button.primary, form button, .browser button { background: #0b57d0; color: white; border: 1px solid #0b57d0; border-radius: 6px; cursor: pointer; }
button.ghost, a.ghost { background: white; color: #1c1c1c; border: 1px solid #c5cad3; border-radius: 6px; cursor: pointer; text-decoration: none; display: inline-block; padding: .4rem .6rem; margin: .15rem .15rem .15rem 0; font: inherit; }
/* Shared action buttons use semantic variants instead of location-specific styles. */
.action-button {
  display: inline-block;
  box-sizing: border-box;
  margin: 0;
  padding: .35rem .65rem;
  font: inherit;
  font-weight: 650;
  line-height: 1.25;
  border: 1px solid transparent;
  border-radius: 6px;
  cursor: pointer;
  text-decoration: none;
  box-shadow: 0 1px 2px rgba(0,0,0,.08);
}
.action-button.action-secondary { background: #fff; color: #1c1c1c; border-color: #c5cad3; }
.action-button.action-primary { background: #0b57d0; color: #fff; border-color: #0b57d0; }
.action-button.action-danger { background: #b91c1c; color: #fff; border-color: #b91c1c; }
.action-button.action-report { background: #c2410c; color: #fff; border-color: #c2410c; }
.action-button:focus-visible { outline: 2px solid #0b57d0; outline-offset: 2px; }
.action-button:disabled { opacity: .5; cursor: not-allowed; }
/* Reusable mark for a control that still has items to consult.
   The border and the pulse use --attention, which follows the theme accent
   --bot-switch-active and falls back to the light primary. A theme may set
   --attention itself. Background and text stay with the current theme.
   .attention-seen keeps the border and stops the pulse, for example after
   the matching window was opened. Reduced motion keeps the border and drops
   the animation. Theme CSS comes later, so the border uses !important: a
   theme rule such as .action-button.action-secondary is more specific than
   .attention. */
.attention {
  border-color: var(--attention) !important;
}
.attention:not(.attention-seen) {
  animation: attention-pulse 2s ease-in-out infinite;
}
@keyframes attention-pulse {
  0%, 100% { box-shadow: 0 1px 2px rgba(0,0,0,.08), 0 0 0 0 color-mix(in srgb, var(--attention) 64%, transparent); }
  50% { box-shadow: 0 1px 2px rgba(0,0,0,.08), 0 0 0 .5rem transparent; }
}
@media (prefers-reduced-motion: reduce) {
  .attention { animation: none !important; }
}
/* Reusable border-color-only hover treatment; it never changes layout or backgrounds. */
.hover-border:hover,
.hover-border:focus-visible { border-color: currentColor; }
/* button.ghost and .msg-img set display, which would ignore the hidden attribute. */
[hidden] { display: none !important; }
.browser { background: #f7f8fa; border: 1px solid #e1e4ea; border-radius: 8px; padding: .6rem .8rem; margin-bottom: .6rem; }
.browser ul { list-style: none; padding: 0; margin: .4rem 0; max-height: 220px; overflow: auto; }
.browser li button { background: transparent; color: #0b57d0; border: none; cursor: pointer; padding: .2rem 0; }
fieldset.soon { opacity: .45; border: 1px dashed #b9b9b9; border-radius: 8px; }
.row { display: flex; flex-wrap: wrap; gap: .5rem; align-items: center; }
.chat { display: grid; grid-template-columns: 260px 1fr; min-height: 440px; border: 1px solid #e1e4ea; border-radius: 10px; overflow: hidden; background: white; }
.chat-panel-card { display: flex; flex-direction: column; min-height: 0; box-sizing: border-box; }
.chat-panel-card.card { margin-bottom: 0; }
.chat-panel-card > .chat { flex: 1 1 auto; min-height: 0; }
.people { background: #f7f8fa; border-right: 1px solid #e1e4ea; overflow: auto; }
.people h3 { font-size: .85rem; margin: .7rem .8rem .3rem; color: #444; }
.person, button.pick { box-sizing: border-box; width: 100%; text-align: left; background: transparent; color: inherit; border: none; border-bottom: 1px solid #eceff3; padding: .55rem .8rem; cursor: pointer; }
.person.known { display: flex; align-items: center; gap: .55rem; flex-wrap: wrap; }
button.pick { border-bottom: none; padding-bottom: .2rem; }
.person button.pick { display: flex; align-items: center; gap: .55rem; min-width: 0; padding: .2rem 0; }
.person button.pick span { min-width: 0; }
.person.active { background: #e7f0fb; }
.person.active button.pick { background: #e7f0fb; }
.person small { display: block; color: #555; font-size: .78rem; }
.bot-person { display: grid; grid-template-columns: 2.5rem max-content max-content max-content minmax(0, 1fr); grid-template-areas: "avatar name llm switch fill" "hint hint hint hint hint"; align-items: center; column-gap: .35rem; row-gap: 0; }
.bot-avatar-pick { grid-area: avatar; width: auto; padding: 0; margin: .15rem 0; border: 0; background: transparent; cursor: pointer; }
.bot-name-pick { grid-area: name; padding: .2rem 0; margin: 0; border: 0; background: transparent; color: inherit; font: inherit; cursor: pointer; }
.bot-name-pick:hover { text-decoration: underline; }
.bot-person > .llm { grid-area: llm; margin: 0; }
.bot-list-hint { grid-area: hint; width: 100%; box-sizing: border-box; }
.bot-model-toggle { --switch-track: #c5cad3; --switch-active: #0b57d0; --switch-knob: #fff; display: inline-flex; flex: 0 0 auto; align-items: center; gap: .4rem; padding: .2rem .35rem; margin: 0; border: 1px solid transparent; border-radius: 999px; background: transparent; color: inherit; font: inherit; font-size: .76rem; font-weight: 600; cursor: pointer; }
.bot-person .bot-model-toggle { grid-area: switch; }
.bot-model-toggle:hover { background: rgba(11, 87, 208, .08); }
.bot-model-toggle:focus-visible { outline: 2px solid var(--switch-active); outline-offset: 2px; }
.bot-switch { position: relative; display: inline-block; flex: none; width: 2rem; height: 1.15rem; border-radius: 999px; background: var(--switch-track); transition: background .18s ease; }
.bot-switch i { position: absolute; top: .15rem; left: .15rem; width: .85rem; height: .85rem; border-radius: 50%; background: var(--switch-knob); box-shadow: 0 1px 2px rgba(0,0,0,.25); transition: transform .18s ease; }
.bot-model-toggle[aria-checked="true"] .bot-switch { background: var(--switch-active); }
.bot-model-toggle[aria-checked="true"] .bot-switch i { transform: translateX(.85rem); }
.thread { position: relative; z-index: 1; display: flex; flex-direction: column; min-width: 0; min-height: 0; }
.msgs { flex: 1; overflow: auto; padding: .8rem 1rem; min-height: 0; }
.msg { display: flex; gap: .6rem; align-items: flex-start; margin: 0 0 .7rem; }
.msg .body { min-width: 0; flex: 1; }
.msg .who, .post .who { display: inline-flex; align-items: baseline; gap: .4rem; max-width: 100%; margin: 0 0 .35rem; padding: .12rem .55rem; border: 1px solid #c5ceda; border-radius: 999px; background: #e8edf5; color: #1a2332; font-size: .82rem; font-weight: 650; }
.msg .who time, .post .who time { font-weight: 450; color: #4d5968; font-size: .78rem; }
.msg .text { white-space: pre-wrap; word-break: break-word; }
.msg .text.rich, #reports-list .text.rich { white-space: normal; }
.rich h1, .rich h2, .rich h3, .rich h4, .rich h5, .rich h6 { margin: .45rem 0 .15rem; line-height: 1.3; font-weight: 650; }
.rich h1 { font-size: 1.15rem; }
.rich h2 { font-size: 1.05rem; }
.rich h3 { font-size: 1rem; }
.rich h4, .rich h5, .rich h6 { font-size: .95rem; }
.rich hr, .doc hr { border: 0; border-top: 1px solid #c5cad3; margin: .75rem 0; height: 0; }
.post { display: flex; gap: .75rem; padding: .7rem .15rem; border-top: 1px solid #eef0f3; }
.post:first-child { border-top: none; }
.avatar { width: 2.5rem; height: 2.5rem; border-radius: 50%; display: flex; align-items: center; justify-content: center; font-size: .78rem; font-weight: 700; flex: none; object-fit: cover; background: #e7eaf0; }
img.avatar { display: block; }
.avatar-picks { max-height: 24rem; overflow: auto; margin: .45rem 0 .2rem; }
.avatar-sheet { margin: .35rem 0 .7rem; }
.avatar-sheet h3 { font-size: .92rem; margin: 0 0 .3rem; font-weight: 650; }
.avatar-grid { display: flex; flex-wrap: wrap; gap: .35rem; }
button.avatar-pick { width: 2.75rem; height: 2.75rem; padding: 0; margin: 0; border-radius: 50%; border: 2px solid transparent; background: transparent; cursor: pointer; }
button.avatar-pick img { width: 100%; height: 100%; border-radius: 50%; object-fit: cover; display: block; background: #e7eaf0; }
button.avatar-pick.mine { border-color: #0b57d0; }
#avatar-hover { position: fixed; z-index: 85; width: 96px; height: 96px; padding: 0; border-radius: 50%; border: 1px solid #c5ceda; background: #e7eaf0; box-shadow: 0 8px 24px rgba(0,0,0,.28); pointer-events: none; }
#avatar-hover img { width: 96px; height: 96px; border-radius: 50%; object-fit: cover; display: block; }
button.person { display: flex; align-items: center; gap: .55rem; }
.llm { display: inline-flex; align-items: center; gap: .28rem; margin-left: .4rem; font-style: normal; font-size: .68rem; font-weight: 700; letter-spacing: .03em; color: #5c6570; vertical-align: middle; }
.llm i { width: .55rem; height: .55rem; border-radius: 50%; background: #9aa0a6; display: inline-block; }
.llm.on { color: #146c2e; }
.llm.on i { background: #1b8a3e; }
.incompat { display: inline-flex; align-items: center; gap: .28rem; margin-left: .35rem; font-style: normal; font-size: .68rem; font-weight: 700; letter-spacing: .03em; color: #9a3412; vertical-align: middle; }
.incompat i { width: .55rem; height: .55rem; border-radius: 50%; background: #c2410c; display: inline-block; }
.incompat.dirty { color: #3f4c6b; }
.incompat.dirty i { background: #5c6b8a; }
.wall-sync, .delivery-status, .sync-dot { width: .7rem; height: .7rem; border-radius: 50%; display: inline-block; vertical-align: middle; flex: none; margin: 0 .15rem; background: #9aa0a6; }
.wall-sync.ok, .delivery-status.ok, .sync-dot.ok { background: #1b8a3e; }
.wall-sync.wait, .delivery-status.wait, .sync-dot.wait { background: #e6a100; }
.wall-sync.off, .delivery-status.off, .sync-dot.off { background: #c5221f; }
.bot-wait { flex: 1 0 100%; display: flex; align-items: center; gap: .45rem; margin: .15rem 0 0; color: #3c4450; font-size: .9rem; }
.spin { width: .85rem; height: .85rem; box-sizing: border-box; border: 2px solid #c5cad3; border-top-color: #0b57d0; border-radius: 50%; animation: botspin .8s linear infinite; }
@keyframes botspin { to { transform: rotate(360deg); } }
.post-body { min-width: 0; flex: 1; }
.rich { white-space: normal; word-break: break-word; }
.msg.bot-streaming .rich::after { content: '▍'; animation: bot-cursor 1s steps(2, start) infinite; }
@keyframes bot-cursor { to { visibility: hidden; } }
.rich p { margin: .15rem 0; }
.rich blockquote { margin: .35rem 0; padding: .15rem .7rem; border-left: 3px solid #c5cad3; color: #333; }
.rich pre.code { position: relative; background: #f3f4f6; padding: 1.75rem .7rem .55rem; overflow: auto; border-radius: 6px; white-space: pre-wrap; }
.rich code { background: #f3f4f6; padding: 0 .25rem; border-radius: 4px; font-family: ui-monospace, SFMono-Regular, monospace; font-size: .9em; }
.rich pre.code code { background: none; padding: 0; }
.msg-head { display: flex; align-items: center; flex-wrap: wrap; gap: .35rem .45rem; margin: 0 0 .35rem; }
.msg-head .who { margin: 0; }
button.copy-msg, button.copy-code { padding: .1rem .45rem; font-size: .75rem; margin: 0; }
button.copy-code { position: absolute; top: .3rem; right: .3rem; }
.tok-k { color: #0550ae; }
.tok-s { color: #0a7a32; }
.tok-n { color: #953800; }
.tok-c { color: #6a737d; font-style: italic; }
.tok-t { color: #a31515; }
.rich ul, .rich ol { margin: .2rem 0 .2rem 1.2rem; }
.rich a { color: #0b57d0; }
.rich table { border-collapse: collapse; margin: .45rem 0; max-width: 100%; }
.rich th, .rich td { border: 1px solid #c5cad3; padding: .2rem .45rem; vertical-align: top; text-align: left; }
.rich th { background: #f3f4f6; }
.rich th.c, .rich td.c { text-align: center; }
.rich th.r, .rich td.r { text-align: right; }
.msg-img { display: block; max-width: min(100%, 28rem); max-height: 20rem; width: auto; height: auto; object-fit: contain; margin: .35rem 0; border-radius: 8px; background: #eef0f3; }
/* Keep the reaction picker above tooltips and avatar previews, below dialogs. */
#emoji-pop { position: fixed; z-index: 88; box-sizing: border-box; width: 16.5rem; padding: .35rem; background: #fff; border: 1px solid #c5ceda; border-radius: 8px; box-shadow: 0 8px 24px rgba(0,0,0,.12); }
#emoji-pop button { font-size: 1.25rem; line-height: 1; padding: .2rem .28rem; margin: 0; border: 0; background: transparent; cursor: pointer; }
#cmd-pop { position: fixed; z-index: 70; box-sizing: border-box; min-width: 16rem; max-width: 28rem; padding: .25rem; background: #fff; border: 1px solid #c5ceda; border-radius: 8px; box-shadow: 0 8px 24px rgba(0,0,0,.12); }
#cmd-pop button { display: block; width: 100%; text-align: left; margin: 0; padding: .35rem .5rem; background: transparent; color: inherit; border: 0; border-radius: 6px; cursor: pointer; }
#cmd-pop button.on { background: #e7f0fb; }
#cmd-pop code { font-weight: 700; }
#cmd-pop span { color: #555; margin-left: .45rem; }
.attach { display: flex; flex-wrap: wrap; gap: .35rem .6rem; align-items: center; }
.spoiler { background: #202225; color: transparent; border-radius: 3px; cursor: pointer; user-select: none; }
.spoiler.open { color: inherit; background: #eceff3; user-select: text; }
.msg-actions { margin-top: .25rem; }
/* Action rows share alignment and spacing across the Wall and community items. */
.action-row { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: .4rem; margin-top: .55rem; }
.action-row button { margin: 0; }
.reacts { display: flex; flex-wrap: wrap; gap: .3rem; margin-top: .4rem; align-items: center; }
.reacts button { font-size: .95rem; padding: .12rem .45rem; }
.reacts button.mine { border-color: #0b57d0; background: #e7f0fb; }
.composer { display: flex; flex-wrap: wrap; gap: .4rem; padding: .6rem; border-top: 1px solid #eceff3; }
.composer input { flex: 1; }
.wall-composer { flex-direction: column; align-items: stretch; }
.fmtbar { display: flex; flex-wrap: wrap; gap: .25rem; }
.fmtbar button { min-width: 2.1rem; padding: .2rem .45rem; }
.wall-composer textarea { width: 100%; min-height: 6.5rem; resize: vertical; font: inherit; box-sizing: border-box; }
.poll-options { width: 100%; min-height: 4.5rem; resize: vertical; font: inherit; box-sizing: border-box; }
.community-composer .composer { border-top: 0; padding: 0; }
.idea-title-input { width: 100%; box-sizing: border-box; }
#description { width: 100%; box-sizing: border-box; resize: vertical; }
.profile-description { display: block; white-space: pre-wrap; word-break: break-word; }
.poll-title { margin: .15rem 0 .6rem; font-size: 1.15rem; line-height: 1.3; }
.poll-options-list { list-style: none; padding: 0; margin: .35rem 0 .55rem; display: grid; gap: .35rem; }
.poll-options-list .poll-option { display: block; width: 100%; text-align: left; }
.preview { background: #f7f8fa; border: 1px dashed #d0d4dc; border-radius: 8px; padding: .45rem .7rem; }
.preview .meta { margin-bottom: .2rem; }
.dropdown { background: white; border: 1px solid #e1e4ea; border-radius: 10px; margin: 0 0 .9rem; }
.dropdown summary { display: flex; align-items: center; gap: .5rem; padding: .5rem .75rem; cursor: pointer; font-weight: 650; list-style: none; }
.dropdown summary::-webkit-details-marker { display: none; }
.dropdown summary .info { flex: none; }
.dropdown summary::after { content: ""; margin-left: auto; flex: none; width: .45rem; height: .45rem; border-right: 2px solid currentColor; border-bottom: 2px solid currentColor; transform: rotate(-45deg); }
.dropdown[open] summary::after { transform: rotate(45deg); }
.dropdown .dropdown-body { padding: .2rem .75rem .55rem; border-top: 1px solid rgba(127, 127, 127, .28); border-top-color: color-mix(in srgb, currentColor 18%, transparent); }
.doc { line-height: 1.45; color: inherit; }
.doc h1 { font-size: 1.35rem; }
.doc h2 { font-size: 1.15rem; margin-top: 1.2rem; }
.doc h3 { font-size: 1.02rem; margin-top: 1rem; }
.doc pre, .doc code { background: rgba(127, 127, 127, .18); background: color-mix(in srgb, currentColor 14%, transparent); color: inherit; }
.doc pre { padding: .55rem .7rem; overflow: auto; border-radius: 6px; }
.doc code { font-family: ui-monospace, SFMono-Regular, monospace; font-size: .9em; }
.doc pre code { background: none; }
.doc table { border-collapse: collapse; margin: .6rem 0; }
.doc th, .doc td { border: 1px solid rgba(127, 127, 127, .45); border-color: color-mix(in srgb, currentColor 35%, transparent); padding: .25rem .45rem; vertical-align: top; }
.doc blockquote { margin: .6rem 0; padding-left: .7rem; border-left: 3px solid rgba(127, 127, 127, .55); border-left-color: color-mix(in srgb, currentColor 40%, transparent); }
.doc img { max-width: 100%; height: auto; }
.doc img[src$="f2f_alt.png"] { width: 8rem; height: auto; }
.doc a { text-decoration: underline; }
#docs-pick { width: min(100%, 32rem); }
/* The documentation panel scrolls with the window. The button stays in reach
   after a long guide has been scrolled. */
#docs-top { position: fixed; right: 1rem; bottom: 1rem; z-index: 40; }
.bar { height: 8px; background: #e6e8ec; border-radius: 99px; margin: .25rem 0; }
.bar span { display: block; height: 100%; background: #0b57d0; border-radius: 99px; }
.meta { color: #555; font-size: .85rem; }
ul.plain { padding-left: 1.1rem; }
.hook { display: block; margin: .2rem 0 .6rem; }
.hook label { display: inline; margin: 0; }
.hook-url { word-break: break-all; }
#mod-prompt { width: min(100%, 36rem); min-height: 8rem; resize: vertical; font: inherit; box-sizing: border-box; display: block; }
/* The notice sits between the tabs and the panel. A hidden banner takes no
   space, so the tabs stay close to the content. A filled notice is a banner:
   warnings stay readable even when a theme recolors links. The cross on the
   right hides the banner. A confirmation also hides itself after a few seconds. */
#notice { min-height: 0; margin: 0; }
#notice:not([hidden]) {
  display: flex;
  align-items: flex-start;
  gap: .65rem;
  margin: .25rem 0 .55rem;
  padding: .4rem .4rem .4rem .75rem;
  border-radius: 8px;
  border: 1px solid #b45309;
  border-left-width: 4px;
  background: #fff7ed;
  color: #7c2d12 !important;
  font-weight: 650;
  line-height: 1.45;
  overflow-wrap: anywhere;
}
#notice-text { flex: 1 1 auto; min-width: 0; padding: .1rem 0; }
/* The cross stays at the far right and keeps the banner color, including
   when a theme restyles ghost buttons. */
#notice button.notice-x {
  flex: none;
  width: 1.7rem;
  height: 1.7rem;
  margin: 0;
  padding: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 1.25rem;
  font-weight: 650;
  line-height: 1;
  background: transparent !important;
  color: inherit !important;
  border: 1px solid color-mix(in srgb, currentColor 40%, transparent) !important;
  border-radius: 6px;
  cursor: pointer;
}
#notice.notice-ok:not([hidden]) {
  border-color: #2f6f4e;
  background: #eef8f1;
  color: #14532d !important;
  font-weight: 600;
}
#notice.notice-info:not([hidden]) {
  border-color: #0b57d0;
  background: #eef4ff;
  color: #0b3a82 !important;
  font-weight: 600;
}
.split { display: grid; grid-template-columns: 1fr 1fr; gap: .8rem; }
@media (max-width: 760px) {
  .chat { grid-template-columns: 1fr; }
  .people { border-right: none; border-bottom: 1px solid #e1e4ea; max-height: 200px; }
  .split { grid-template-columns: 1fr; }
}
</style>
`

// homeHTML is the tabbed markup, including the theme stylesheet slot.
const homeHTML = `<style id="template-css">__EXTRA_CSS__</style>
</head>
<body>
<div class="topbar">
<h1 class="brand"><img class="mark" src="/f2f_alt.png" alt="" width="53" height="53">f2f</h1>
<div class="topbar-actions">
<div class="topbar-admin">
<button type="button" class="action-button action-secondary" id="exposure-open" hidden data-t="exposure_open" data-tip-key="exposure_help"></button>
<button type="button" class="action-button action-secondary" id="reports-open" hidden data-t="reports_open" data-tip-key="reports_help"></button>
</div>
<div class="topbar-voice">
<a class="action-button action-secondary" id="voice-link" href="/voice" data-t="voice_title"></a>
</div>
<div class="topbar-user">
<button type="button" class="action-button action-secondary" id="docs-link" data-t="tab_docs"></button>
<button type="button" class="action-button action-secondary" id="terms-open" hidden data-t="terms_open" data-tip-key="terms_help"></button>
</div>
</div>
</div>
<div class="status-row">
  <p id="banner" class="banner wait"></p>
  <p id="index-status" class="banner wait" hidden><span id="index-status-text"></span> <button type="button" class="action-button action-secondary" id="index-pause"></button></p>
  <div id="ctx-bar" hidden>
    <label><span data-t="communities"></span>
      <select id="ctx-community"></select>
    </label>
  </div>
</div>
<div id="terms-box" hidden>
  <div class="terms-card" role="dialog" aria-modal="true" aria-labelledby="terms-title">
    <h2 id="terms-title" data-t="terms_title"></h2>
    <div id="terms-text"></div>
    <p class="row">
      <button type="button" class="action-button action-primary" id="terms-accept" data-t="terms_accept"></button>
      <button type="button" class="action-button action-secondary" id="terms-close" data-t="terms_close"></button>
    </p>
  </div>
</div>
<div id="reports-box" hidden>
  <div class="terms-card" role="dialog" aria-modal="true" aria-labelledby="reports-title">
    <div class="dialog-bar">
      <h2 id="reports-title" data-t="reports_title"></h2>
      <button type="button" class="ghost dialog-x" id="reports-close" data-tip-key="reports_close">×</button>
    </div>
    <div id="reports-list"></div>
  </div>
</div>
<div id="exposure-box" hidden>
  <div class="terms-card" role="dialog" aria-modal="true" aria-labelledby="exposure-title">
    <div class="dialog-bar">
      <h2 id="exposure-title" data-t="exposure_title"></h2>
      <button type="button" class="ghost dialog-x" id="exposure-close" data-tip-key="exposure_close">×</button>
    </div>
    <div id="exposure-list"></div>
  </div>
</div>
<p id="index-memory" class="banner wait" hidden></p>
<div id="ui-disconnected" class="banner bad" role="alert" hidden>
  <strong data-t="ui_disconnected_title"></strong>
  <span data-t="ui_disconnected_text"></span>
</div>
<nav class="tabs" role="tablist">
  <button type="button" role="tab" data-tab="wall" data-t="tab_wall"></button>
  <button type="button" role="tab" data-tab="pm" data-t="tab_pm"></button>
  <button type="button" role="tab" data-tab="room" data-t="tab_room"></button>
  <button type="button" role="tab" data-tab="polls" data-t="tab_polls"></button>
  <button type="button" role="tab" data-tab="ideas" data-t="tab_ideas"></button>
  <button type="button" role="tab" data-tab="transfers" data-t="tab_transfers"></button>
  <button type="button" role="tab" data-tab="settings" data-t="tab_settings"></button>
</nav>
<div id="notice" hidden>
  <span id="notice-text"></span>
  <button type="button" class="ghost notice-x" id="notice-close" data-tip-key="notice_close">×</button>
</div>

<section id="panel-settings" class="panel" hidden>
  <h2><span data-t="tab_settings"></span> <button type="button" class="info" data-tip-key="settings_help">i</button></h2>
  <details class="dropdown" data-section="server">
    <summary><span data-t="server"></span> <button type="button" class="info" data-tip-key="server_zone_help">i</button></summary>
    <div class="dropdown-body">
      <form id="form-server">
        <label><span data-t="server_address"></span> <button type="button" class="info" data-tip-key="server_field_help">i</button></label>
        <input id="server-url" name="url" style="width:min(100%,420px)">
        <button class="action-button action-primary" data-t="update_server"></button>
      </form>
      <p><strong data-t="listen"></strong> <span id="listen-addr"></span> <button type="button" class="info" data-tip-key="listen_help">i</button></p>
    </div>
  </details>
  <details class="dropdown" data-section="language">
    <summary><span data-t="language"></span> <button type="button" class="info" data-tip-key="language_zone_help">i</button></summary>
    <div class="dropdown-body">
      <label><span data-t="language"></span> <button type="button" class="info" data-tip-key="language_help">i</button>
        <select id="lang">
          <option value="fr_FR">Français</option>
          <option value="en_US">English</option>
        </select>
      </label>
    </div>
  </details>
  <details class="dropdown" data-section="template">
    <summary><span data-t="template"></span> <button type="button" class="info" data-tip-key="appearance_help">i</button></summary>
    <div class="dropdown-body">
      <div class="template-choice">
        <label><span data-t="template"></span> <button type="button" class="info" data-tip-key="template_list_help">i</button>
          <select id="template-id">
            <option value="light">light</option>
            <option value="dark">dark</option>
            <option value="waste">waste</option>
          </select>
        </label>
        <span id="template-history" tabindex="0" data-t="template_history" data-tip="" hidden></span>
        <button type="button" class="action-button action-report" id="template-report" hidden data-t="template_report" data-tip-key="template_report_help"></button>
        <button type="button" class="action-button action-danger" id="template-remove" hidden data-t="template_remove" data-tip-key="template_remove_help"></button>
      </div>
      <p id="template-status" class="meta"></p>
      <form id="form-archive">
        <input name="tname" data-ph="name" required>
        <input type="file" name="archive" accept=".zip" required>
        <button class="action-button action-primary" data-t="template_upload"></button>
        <button type="button" class="info" data-tip-key="template_archive_help">i</button>
      </form>
      <p class="bot-wait" id="template-upload-wait" hidden><span class="spin"></span><span data-t="template_upload_waiting"></span></p>
    </div>
  </details>
  <details class="dropdown" data-section="communities">
    <summary><span data-t="communities"></span> <button type="button" class="info" data-tip-key="communities_help">i</button></summary>
    <div class="dropdown-body">
      <ul id="community-list" class="plain"></ul>
      <p id="invite-status" class="meta"></p>
      <h3><span data-t="add_community"></span> <button type="button" class="info" data-tip-key="secret_help">i</button> <button type="button" class="info" data-tip-key="pow_help">i</button></h3>
      <form id="form-community">
        <input name="name" data-ph="name" required>
        <input name="secret" data-ph="secret" required style="width:min(100%,320px)">
        <button class="action-button action-primary" data-t="add"></button>
        <span id="powstatus" class="meta"></span>
      </form>
      <h3><span data-t="import_invite"></span> <button type="button" class="info" data-tip-key="import_hint">i</button></h3>
      <input type="file" id="invite-file" accept=".f2finvite,application/json">
    </div>
  </details>
  <details class="dropdown" data-section="moderation">
    <summary><span data-t="mod_policy"></span> <button type="button" class="info" data-tip-key="mod_policy_help">i</button></summary>
    <div class="dropdown-body">
      <p id="mod-policy-none" class="help" data-t="mod_policy_none"></p>
      <form id="form-mod-policy" hidden>
        <p id="mod-policy-off" class="help" data-t="mod_policy_no_ollama" hidden></p>
        <p><label><span data-t="mod_community"></span><br>
          <select id="mod-community"></select></label></p>
        <p><label><span data-t="mod_level"></span> <button type="button" class="info" data-tip-key="mod_level_help">i</button><br>
          <select id="mod-level">
            <option value="off" data-t="mod_level_off"></option>
            <option value="warn" data-t="mod_level_warn"></option>
            <option value="censor" data-t="mod_level_censor"></option>
            <option value="ban" data-t="mod_level_ban"></option>
          </select></label></p>
        <p><label><span data-t="mod_prompt"></span> <button type="button" class="info" data-tip-key="mod_prompt_help">i</button><br>
          <textarea id="mod-prompt" rows="6" data-ph="mod_prompt_ph"></textarea></label></p>
        <button class="action-button action-primary" data-t="save"></button>
      </form>
    </div>
  </details>
  <details class="dropdown" data-section="shared">
    <summary><span data-t="shared_dirs"></span> <button type="button" class="info" data-tip-key="shared_help">i</button></summary>
    <div class="dropdown-body">
      <div class="browser">
        <p><span data-t="browse_current"></span> <strong id="browse-path"></strong></p>
        <button type="button" class="action-button action-secondary" id="browse-up" data-t="browse_up"></button>
        <ul id="browse-list"></ul>
      </div>
      <div class="row">
        <label><span data-t="community_optional"></span> <button type="button" class="info" data-tip-key="share_scope_help">i</button>
          <select id="share-community"></select>
        </label>
        <button type="button" class="action-button action-primary" id="browse-share" data-t="browse_share"></button>
        <button type="button" class="info" data-tip-key="share_folder_help">i</button>
      </div>
      <p id="files-disabled-share" class="help" hidden data-t="files_disabled"></p>
      <p id="share-status" class="help"></p>
      <div class="row">
        <button type="button" class="action-button action-secondary" id="reindex-all" data-t="reindex_all"></button>
        <button type="button" class="info" data-tip-key="reindex_help">i</button>
      </div>
      <p id="reindex-status" class="help"></p>
      <ul id="shared-list" class="plain"></ul>
    </div>
  </details>
  <details class="dropdown" data-section="downloads">
    <summary><span data-t="download_title"></span> <button type="button" class="info" data-tip-key="download_help">i</button></summary>
    <div class="dropdown-body">
      <p><span data-t="download_current"></span> <button type="button" class="info" data-tip-key="download_folder_help">i</button> <strong id="dl-current"></strong></p>
      <div class="browser">
        <p><span data-t="browse_current"></span> <strong id="dl-path"></strong></p>
        <button type="button" class="action-button action-secondary" id="dl-up" data-t="browse_up"></button>
        <ul id="dl-list"></ul>
      </div>
      <button type="button" class="action-button action-primary" id="dl-use" data-t="download_use"></button>
      <button type="button" class="info" data-tip-key="download_use_help">i</button>
      <label><input type="checkbox" id="dl-share"> <span data-t="download_share"></span> <button type="button" class="info" data-tip-key="download_share_help">i</button></label>
      <label><span data-t="max_downloads"></span> <button type="button" class="info" data-tip-key="max_downloads_help">i</button> <input id="max-downloads" type="number" min="1" max="32" step="1" style="width:70px"></label>
      <label><span data-t="max_uploads"></span> <button type="button" class="info" data-tip-key="max_uploads_help">i</button> <input id="max-uploads" type="number" min="1" max="32" step="1" style="width:70px"></label>
      <label><span data-t="upload_mbps"></span> <button type="button" class="info" data-tip-key="upload_mbps_help">i</button> <input id="upload-mbps" type="number" min="-1" max="1024" step="1" style="width:70px"></label>
      <p id="dl-status" class="help"></p>
    </div>
  </details>
  <details class="dropdown" data-section="avatar">
    <summary><span data-t="avatar"></span> <button type="button" class="info" data-tip-key="avatar_hint">i</button></summary>
    <div class="dropdown-body">
      <form id="form-nick" class="row">
        <label><span data-t="nickname"></span> <button type="button" class="info" data-tip-key="nickname_help">i</button></label>
        <input id="nick" name="nick" maxlength="16" data-ph="nickname_placeholder" style="width:min(100%,240px)">
        <button class="action-button action-primary" data-t="save"></button>
      </form>
      <form id="form-description" class="row">
        <label><span data-t="description"></span> <button type="button" class="info" data-tip-key="description_help">i</button></label>
        <textarea id="description" name="description" rows="2" maxlength="32" data-ph="description_placeholder"></textarea>
        <button class="action-button action-primary" data-t="save"></button>
      </form>
      <p class="row"><span data-t="avatar_pick"></span> <button type="button" class="info" data-tip-key="avatar_pick_help">i</button></p>
      <div id="avatar-picks" class="avatar-picks" hidden></div>
      <form id="form-avatar" class="row">
        <img id="avatar-preview" class="avatar" alt="" hidden>
        <span data-t="avatar_upload_own"></span>
        <input type="file" name="file" accept="image/*">
        <button class="action-button action-primary" data-t="upload_avatar"></button>
        <button type="button" class="info" data-tip-key="avatar_file_help">i</button>
      </form>
      <p class="bot-wait" id="avatar-wait" hidden><span class="spin"></span><span data-t="avatar_updating"></span></p>
      <label><input id="persist-chat-outbox" type="checkbox"> <span data-t="persist_chat_outbox"></span> <button type="button" class="info" data-tip-key="persist_chat_outbox_help">i</button></label>
    </div>
  </details>
  <details class="dropdown" id="backup" data-section="backup">
    <summary><span data-t="backup_title"></span> <button type="button" class="info" data-tip-key="backup_help">i</button></summary>
    <div class="dropdown-body">
      <fieldset class="soon" disabled>
        <form>
          <input data-ph="name" disabled>
          <input type="number" data-ph="quota" disabled style="width:100px">
          <button disabled class="action-button action-primary" data-t="offer_space"></button>
        </form>
        <form autocomplete="off">
          <span class="fake-field" data-t="backup_path"></span>
          <input data-ph="name" disabled>
          <button disabled class="action-button action-primary" data-t="request_backup"></button>
        </form>
      </fieldset>
    </div>
  </details>
  <details class="dropdown" id="git-update" data-section="git">
    <summary><span data-t="git_title"></span> <button type="button" class="info" data-tip-key="git_help">i</button></summary>
    <div class="dropdown-body">
      <p id="update-stale" class="help" hidden></p>
      <p id="update-http" class="help" hidden></p>
      <p><span data-t="update_source_label"></span><span id="update-source"></span></p>
      <p><span data-t="update_channel_label"></span><span id="update-channel"></span><select id="update-channel-select" hidden><option value="stable" data-t="update_channel_stable"></option><option value="unstable" data-t="update_channel_unstable"></option><option value="dev" data-t="update_channel_dev"></option></select></p>
      <p><span data-t="update_url_label"></span><code id="update-url"></code></p>
      <label><input type="checkbox" id="git-auto"> <span data-t="git_auto"></span> <button type="button" class="info" data-tip-key="git_auto_help">i</button></label>
      <label><input type="checkbox" id="git-auto-install" disabled> <span data-t="git_auto_install"></span> <button type="button" class="info" data-tip-key="git_auto_install_help">i</button></label>
      <p id="git-status" class="help"></p>
    </div>
  </details>
</section>

<section id="panel-pm" class="panel" hidden>
  <section class="card chat-panel-card">
    <h2><span data-t="tab_pm"></span> <button type="button" class="info" data-tip-key="pm_help">i</button></h2>
    <p id="pm-empty" class="help" hidden></p>
    <div class="chat">
      <aside class="people" id="pm-people"></aside>
      <div class="thread">
        <div class="msgs" id="pm-messages"></div>
        <form class="composer" id="form-pm" autocomplete="off">
          <input class="composer-text" autocomplete="off" data-ph="message_placeholder">
          <button type="button" class="ghost emoji-open" data-emoji-for="pm" data-tip-key="emoji_help">☺</button>
          <button type="button" class="action-button action-secondary" id="pm-image" data-t="add_image"></button>
          <button type="button" class="info" data-tip-key="image_help">i</button>
          <button class="action-button action-primary" data-t="send"></button>
          <p class="bot-wait" hidden><span class="spin"></span><span data-t="bot_thinking"></span></p>
        </form>
        <div class="attach">
          <img id="pm-image-preview" class="msg-img" alt="" hidden>
          <span id="pm-image-note" class="meta"></span>
          <button type="button" class="action-button action-secondary" id="pm-image-clear" data-t="remove_image" hidden></button>
        </div>
        <input type="file" id="pm-file" accept="image/jpeg,image/png" hidden>
      </div>
    </div>
  </section>
</section>

<section id="panel-room" class="panel" hidden>
  <section class="card chat-panel-card">
    <h2><span data-t="tab_room"></span> <button type="button" class="info" data-tip-key="room_help">i</button></h2>
    <p id="room-empty" class="help" hidden></p>
    <div class="chat">
      <aside class="people" id="room-people"></aside>
      <div class="thread">
        <div class="msgs" id="room-messages"></div>
        <form class="composer" id="form-room" autocomplete="off">
          <input class="composer-text" autocomplete="off" data-ph="message_placeholder">
          <button type="button" class="ghost emoji-open" data-emoji-for="room" data-tip-key="emoji_help">☺</button>
          <button type="button" class="action-button action-secondary" id="room-image" data-t="add_image"></button>
          <button type="button" class="info" data-tip-key="image_help">i</button>
          <button class="action-button action-primary" data-t="send"></button>
          <p class="bot-wait" hidden><span class="spin"></span><span data-t="bot_thinking"></span></p>
        </form>
        <div class="attach">
          <img id="room-image-preview" class="msg-img" alt="" hidden>
          <span id="room-image-note" class="meta"></span>
          <button type="button" class="action-button action-secondary" id="room-image-clear" data-t="remove_image" hidden></button>
        </div>
        <input type="file" id="room-file" accept="image/jpeg,image/png" hidden>
      </div>
    </div>
  </section>
</section>

<section id="panel-wall" class="panel" hidden>
  <section class="card wall-content">
    <h2><span data-t="tab_wall"></span> <span id="wall-sync" class="wall-sync sync-dot" role="img" hidden></span> <button type="button" class="info" data-tip-key="wall_help">i</button></h2>
    <p id="wall-empty" class="help" hidden></p>
    <p id="wall-locked" class="help" hidden></p>
    <p id="wall-loading" class="banner wait" hidden></p>
    <div class="msgs" id="wall-messages"></div>
    <button type="button" class="action-button action-secondary" id="wall-older" data-t="older" hidden></button>
  </section>
  <details id="wall-composer-section" class="dropdown community-composer">
    <summary data-t="wall_composer_title"></summary>
    <div class="dropdown-body">
      <form class="composer wall-composer" id="form-wall" autocomplete="off">
        <div class="fmtbar" id="wall-fmt">
          <button type="button" class="action-button action-secondary" data-fmt="bold" data-tip-key="fmt_bold"><strong>B</strong></button>
          <button type="button" class="action-button action-secondary" data-fmt="italic" data-tip-key="fmt_italic"><em>I</em></button>
          <button type="button" class="action-button action-secondary" data-fmt="underline" data-tip-key="fmt_underline"><u>U</u></button>
          <button type="button" class="action-button action-secondary" data-fmt="strike" data-tip-key="fmt_strike"><s>S</s></button>
          <button type="button" class="action-button action-secondary" data-fmt="code" data-tip-key="fmt_code">&lt;&gt;</button>
          <button type="button" class="action-button action-secondary" data-fmt="codeblock" data-tip-key="fmt_codeblock">{ }</button>
          <button type="button" class="action-button action-secondary" data-fmt="quote" data-tip-key="fmt_quote">«»</button>
          <button type="button" class="action-button action-secondary" data-fmt="list" data-tip-key="fmt_list">•</button>
          <button type="button" class="action-button action-secondary" data-fmt="table" data-tip-key="fmt_table">▦</button>
          <button type="button" class="action-button action-secondary" data-fmt="link" data-tip-key="fmt_link">URL</button>
          <button type="button" class="action-button action-secondary" data-fmt="spoiler" data-tip-key="fmt_spoiler">██</button>
          <button type="button" class="ghost emoji-open" data-emoji-for="wall" data-tip-key="emoji_help">☺</button>
        </div>
        <textarea class="composer-text" rows="5" autocomplete="off" data-ph="message_placeholder"></textarea>
        <div id="wall-preview" class="preview" hidden></div>
        <div class="attach">
          <img id="wall-image-preview" class="msg-img" alt="" hidden>
          <span id="wall-image-note" class="meta"></span>
          <button type="button" class="action-button action-secondary" id="wall-image-clear" data-t="remove_image" hidden></button>
        </div>
        <div class="row">
          <button type="button" class="action-button action-secondary" id="wall-image" data-t="add_image"></button>
          <button type="button" class="info" id="wall-compose-help" data-tip-key="wall_compose_help">i</button>
          <button type="button" class="info" data-tip-key="image_help">i</button>
          <button class="action-button action-primary" data-t="send"></button>
          <span class="meta" data-t="wall_enter_hint"></span>
        </div>
        <p class="bot-wait" id="wall-wait" hidden><span class="spin"></span><span data-t="wall_reviewing"></span></p>
      </form>
      <input type="file" id="wall-file" accept="image/jpeg,image/png" hidden>
    </div>
  </details>
</section>

<section id="panel-polls" class="panel" hidden>
  <section class="card community-items-display">
    <h2><span data-t="tab_polls"></span> <span id="polls-sync" class="sync-dot" role="img" hidden></span> <button type="button" class="info" data-tip-key="polls_help">i</button></h2>
    <p id="polls-empty" class="help" hidden></p>
    <div id="polls-list" class="community-items"></div>
  </section>
  <details id="polls-composer" class="dropdown community-composer">
    <summary data-t="poll_composer_title"></summary>
    <div class="dropdown-body">
      <form id="form-poll" class="composer wall-composer" autocomplete="off">
        <textarea class="composer-text" rows="3" data-ph="poll_placeholder"></textarea>
        <textarea name="options" class="poll-options" rows="3" data-ph="poll_options_placeholder"></textarea>
        <div class="row">
          <button class="action-button action-primary" data-t="poll_create"></button>
          <button type="button" class="action-button action-secondary" data-community-archives="poll" data-t="archives"></button>
        </div>
      </form>
    </div>
  </details>
</section>

<section id="panel-ideas" class="panel" hidden>
  <section class="card community-items-display">
    <h2><span data-t="tab_ideas"></span> <span id="ideas-sync" class="sync-dot" role="img" hidden></span> <button type="button" class="info" data-tip-key="ideas_help">i</button></h2>
    <p id="ideas-empty" class="help" hidden></p>
    <div id="ideas-list" class="community-items"></div>
  </section>
  <details id="ideas-composer" class="dropdown community-composer">
    <summary data-t="idea_composer_title"></summary>
    <div class="dropdown-body">
      <form id="form-idea" class="composer wall-composer" autocomplete="off">
        <label><span data-t="idea_title"></span>
          <input type="text" name="title" class="idea-title-input" maxlength="200" data-ph="idea_title_placeholder">
        </label>
        <textarea class="composer-text" rows="3" data-ph="idea_placeholder"></textarea>
        <label><input type="checkbox" name="anonymous"> <span data-t="idea_anonymous"></span></label>
        <div class="row">
          <button class="action-button action-primary" data-t="idea_create"></button>
          <button type="button" class="action-button action-secondary" data-community-archives="idea" data-t="archives"></button>
        </div>
      </form>
    </div>
  </details>
</section>

<section id="panel-transfers" class="panel" hidden>
  <section class="card">
    <h2><span data-t="search"></span> <button type="button" class="info" data-tip-key="search_help">i</button></h2>
    <p id="files-disabled" class="help" hidden data-t="files_disabled"></p>
    <form id="form-search" class="row">
      <input name="q" data-ph="search" style="width:min(100%,320px)">
      <select id="search-kind" name="kind"></select>
      <button class="action-button action-primary" data-t="search_button"></button>
    </form>
    <p class="bot-wait" id="search-wait" hidden><span class="spin"></span><span data-t="search_waiting"></span></p>
    <div id="search-results">
      <p id="search-status" class="help" hidden></p>
      <div id="search-local"></div>
      <div id="search-peers"></div>
      <div id="search-recent"></div>
    </div>
  </section>
  <details class="dropdown" id="transfers-drop" open>
    <summary><span data-t="tab_transfers"></span> <button type="button" class="info" data-tip-key="transfers_help">i</button></summary>
    <div class="dropdown-body">
      <div class="split">
        <div>
          <h3><span data-t="incoming"></span> <button type="button" class="info" data-tip-key="incoming_help">i</button></h3>
          <ul id="down-list" class="plain"></ul>
        </div>
        <div>
          <h3><span data-t="outgoing"></span> <button type="button" class="info" data-tip-key="outgoing_help">i</button></h3>
          <ul id="up-list" class="plain"></ul>
        </div>
      </div>
    </div>
  </details>
</section>

<section id="panel-docs" class="panel" hidden>
  <section class="card">
    <h2><span data-t="tab_docs"></span> <button type="button" class="info" data-tip-key="docs_help">i</button></h2>
    <p id="docs-missing" class="help" hidden></p>
    <p id="docs-chooser">
      <label><span data-t="docs_pick"></span>
        <select id="docs-pick"></select>
      </label>
    </p>
    <article id="docs-body" class="doc"></article>
  </section>
</section>
<button type="button" class="action-button action-secondary" id="docs-top" hidden data-t="docs_top" data-tip-key="docs_top_help"></button>

<div id="emoji-pop" hidden></div>
<div id="cmd-pop" hidden></div>
<noscript><p data-t="noscript"></p></noscript>
<script>
`

// homeJS is the page script.
const homeJS = `const T = __TEXTS__;
if (location.search.indexOf('token=') >= 0) {
  history.replaceState(null, '', location.pathname + location.hash);
}
let state = null;
let explicitTab = (location.hash || '').replace(/^#/, '');
let tab = 'settings';
let homeChosen = false;
let selectedPM = 'bot';
let botProfile = 'default';
let browsePath = '';
let browseParent = '';
const tabs = ['wall','pm','room','polls','ideas','transfers','settings'];
var communityItemArchiveVisible = {poll: false, idea: false};
var communityItemBusy = {};
var communityItemBusyCommunity = {};
var communityItemRefreshWait = {poll: false, idea: false};
var communityItemArchiveCommunity = '';

function esc(s) {
  return String(s == null ? '' : s).replace(/[&<>"']/g, function (ch) {
    return {'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[ch];
  });
}
function short(id) { id = String(id || ''); return id.length > 8 ? id.slice(0, 8) : id; }
function fmtBytes(n) {
  n = Number(n) || 0;
  var u = ['o','Ko','Mo','Go'], i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return (i ? n.toFixed(1) : String(n)) + ' ' + u[i];
}
function statusLabel(s) {
  return T['status_' + s] || s || '';
}
function applyTexts() {
  document.querySelectorAll('[data-t]').forEach(function (el) {
    if (T[el.dataset.t] != null) el.textContent = T[el.dataset.t];
  });
  document.querySelectorAll('[data-ph]').forEach(function (el) {
    if (T[el.dataset.ph] != null) el.placeholder = T[el.dataset.ph];
  });
  document.querySelectorAll('[data-tip-key]').forEach(function (el) {
    var v = T[el.dataset.tipKey] || '';
    el.dataset.tip = v;
    el.setAttribute('aria-label', v);
    el.removeAttribute('title');
  });
  refreshTemplateHistory();
}
// placeTip keeps the help bubble inside the window: below the control when
// there is room, otherwise above, then shifted left so it never runs off the side.
// A sentence break in the locale string stays a line break (white-space: pre-wrap).
var tipEl = document.createElement('div');
tipEl.id = 'tip';
tipEl.hidden = true;
tipEl.setAttribute('role', 'tooltip');
document.body.appendChild(tipEl);
var tipAnchor = null;
var tipTimer = 0;
function hideTipNow() {
  clearTimeout(tipTimer);
  tipAnchor = null;
  tipEl.hidden = true;
}
function hideTipSoon() {
  clearTimeout(tipTimer);
  tipTimer = setTimeout(hideTipNow, 220);
}
function tipHost(node) {
  return node && node.closest ? node.closest('[data-tip]') : null;
}
function placeTip(anchor) {
  var text = anchor.dataset.tip || '';
  if (!text) { hideTipNow(); return; }
  clearTimeout(tipTimer);
  tipAnchor = anchor;
  tipEl.textContent = text;
  tipEl.hidden = false;
  tipEl.style.maxWidth = '';
  tipEl.style.maxHeight = '';
  tipEl.style.left = '0px';
  tipEl.style.top = '0px';
  var margin = 8;
  var gap = 6;
  var vw = document.documentElement.clientWidth;
  var vh = document.documentElement.clientHeight;
  tipEl.style.maxWidth = Math.min(360, vw - margin * 2) + 'px';
  var r = anchor.getBoundingClientRect();
  var tw = tipEl.offsetWidth;
  var th = tipEl.offsetHeight;
  var spaceBelow = vh - r.bottom - margin - gap;
  var spaceAbove = r.top - margin - gap;
  var placeBelow = th <= spaceBelow || spaceBelow >= spaceAbove;
  var room = placeBelow ? spaceBelow : spaceAbove;
  if (th > room) {
    tipEl.style.maxHeight = Math.max(72, Math.floor(room)) + 'px';
    th = tipEl.offsetHeight;
    tw = tipEl.offsetWidth;
  }
  var top = placeBelow ? r.bottom + gap : r.top - th - gap;
  if (top < margin) top = margin;
  if (top + th > vh - margin) top = Math.max(margin, vh - margin - th);
  var left = r.left;
  if (left + tw > vw - margin) left = r.right - tw;
  if (left < margin) left = margin;
  if (left + tw > vw - margin) left = Math.max(margin, vw - margin - tw);
  tipEl.style.left = Math.round(left) + 'px';
  tipEl.style.top = Math.round(top) + 'px';
}
document.addEventListener('pointerover', function (ev) {
  if (ev.target === tipEl || tipEl.contains(ev.target)) { clearTimeout(tipTimer); return; }
  var el = tipHost(ev.target);
  if (el && el.dataset.tip) placeTip(el);
});
document.addEventListener('pointerout', function (ev) {
  if (tipEl.hidden) return;
  var to = ev.relatedTarget;
  if (to && (to === tipEl || tipEl.contains(to))) return;
  if (to && tipAnchor && tipAnchor.contains(to)) return;
  var next = tipHost(to);
  if (next && next.dataset.tip) return;
  hideTipSoon();
});
document.addEventListener('focusin', function (ev) {
  var el = tipHost(ev.target);
  if (el && el.dataset.tip) placeTip(el);
});
document.addEventListener('focusout', function () { hideTipSoon(); });
var termsRead = false;
var reportsOpen = false;
var exposureOpen = false;
document.addEventListener('keydown', function (ev) {
  if (ev.key !== 'Escape') return;
  hideTipNow();
  var pop = document.getElementById('emoji-pop');
  if (pop) pop.hidden = true;
  if (exposureOpen) {
    exposureOpen = false;
    paintExposure();
    return;
  }
  if (reportsOpen) {
    reportsOpen = false;
    resetReportWindow();
    paintReports();
    return;
  }
  var box = document.getElementById('terms-box');
  var acceptBtn = document.getElementById('terms-accept');
  if (box && !box.hidden && acceptBtn && acceptBtn.hidden) {
    termsRead = false;
    paintTerms();
  }
});
window.addEventListener('scroll', function (ev) { if (ev.target !== tipEl) hideTipNow(); }, true);
window.addEventListener('resize', hideTipNow);
// noticeHold is how long a confirmation stays before it hides itself.
// A warning stays until the close button.
var noticeTimer = 0;
var noticeHold = 5000;
// notice shows one message between the tabs and the panel.
// An empty text hides the banner. kind is ok, info, or warn. Anything else
// is a warning, so an error stays visible without a separate call.
// The text goes in #notice-text so the close button stays in the banner.
// A confirmation hides itself after noticeHold. A warning or a hint stays
// until the close button. A new message cancels the previous timer.
function notice(text, kind) {
  var el = document.getElementById('notice');
  var body = document.getElementById('notice-text');
  if (noticeTimer) {
    clearTimeout(noticeTimer);
    noticeTimer = 0;
  }
  body.textContent = text || '';
  el.className = '';
  el.removeAttribute('role');
  if (!text) {
    el.hidden = true;
    return;
  }
  if (kind !== 'ok' && kind !== 'info') kind = 'warn';
  el.className = 'notice-' + kind;
  el.setAttribute('role', kind === 'warn' ? 'alert' : 'status');
  el.hidden = false;
  if (kind === 'ok') noticeTimer = setTimeout(closeNotice, noticeHold);
}
// closeNotice hides the banner. The next notice() call shows a new message.
function closeNotice() {
  notice('');
}
document.getElementById('notice-close').addEventListener('click', closeNotice);
function currentCommunity() {
  var sel = document.getElementById('ctx-community');
  return sel ? sel.value : '';
}
function communityItemsEnabled() {
  return !state || state.community_items_enabled !== false;
}
function showTab(name) {
  if ((name === 'polls' || name === 'ideas') && !communityItemsEnabled()) {
    name = 'wall';
  }
  tab = name;
  location.hash = name;
  tabs.forEach(function (id) {
    var panel = document.getElementById('panel-' + id);
    var btn = document.querySelector('[data-tab="' + id + '"]');
    var on = id === name;
    panel.hidden = !on;
    btn.setAttribute('aria-selected', on ? 'true' : 'false');
  });
  var docsPanel = document.getElementById('panel-docs');
  if (docsPanel) docsPanel.hidden = name !== 'docs';
  var ctx = ['pm', 'room', 'wall', 'polls', 'ideas'].indexOf(name) >= 0;
  document.getElementById('ctx-bar').hidden = !ctx;
  document.body.classList.toggle('chat-view', name === 'pm' || name === 'room');
  fitChatPanels();
  if (name === 'settings' && !browsePath) loadBrowse('');
  if (name === 'docs') {
    loadDocs();
    scrollDocsTop();
  } else {
    paintDocsTop();
  }
  if ((name === 'polls' || name === 'ideas') && currentCommunity() && communityItemsEnabled()) {
    communityItemRefreshWait.poll = true;
    communityItemRefreshWait.idea = true;
    paintCommunityItemSync('poll');
    paintCommunityItemSync('idea');
    postJSON('/community-items-refresh', {community: currentCommunity()}).then(function () {
      communityItemRefreshWait.poll = false;
      communityItemRefreshWait.idea = false;
      return tick();
    }).catch(function (e) {
      communityItemRefreshWait.poll = false;
      communityItemRefreshWait.idea = false;
      notice(e.message);
      tick();
    });
  }
}
// fitChatPanels gives the chat card the viewport space left under the shared header and tabs.
function fitChatPanels() {
  ['pm', 'room'].forEach(function (name) {
    var panel = document.getElementById('panel-' + name);
    var card = panel && panel.querySelector('.chat-panel-card');
    if (!card || panel.hidden) return;
    var top = card.getBoundingClientRect().top;
    card.style.height = Math.max(0, window.innerHeight - top - 16) + 'px';
  });
}
window.addEventListener('resize', fitChatPanels);
function chooseHome() {
  if (homeChosen || !state) return;
  homeChosen = true;
  if (explicitTab === 'docs' || tabs.indexOf(explicitTab) >= 0) showTab(explicitTab);
  else showTab(state.communities && state.communities.length ? 'wall' : 'settings');
}
// lockFormButtons disables submit controls without taking ownership of buttons
// that were already disabled by the application.
function lockFormButtons(form) {
  form.querySelectorAll('button[type="submit"], button:not([type]), input[type="submit"]').forEach(function (button) {
    if (!button.disabled && !button.dataset.formPending) {
      button.dataset.formPending = '1';
      button.disabled = true;
    }
  });
}
// setFormBusy reference-counts overlapping requests so one completion cannot
// re-enable a button while another request for the same form is still running.
function setFormBusy(form, busy) {
  if (!form) return;
  var count = Number(form.dataset.pendingCount || 0);
  if (busy) {
    form.dataset.pendingCount = String(count + 1);
    form.dataset.pending = '1';
    lockFormButtons(form);
    return;
  }
  if (count <= 0) return;
  if (count > 1) {
    form.dataset.pendingCount = String(count - 1);
    return;
  }
  form.removeAttribute('data-pending');
  form.removeAttribute('data-pending-count');
  form.querySelectorAll('[data-form-pending]').forEach(function (button) {
    delete button.dataset.formPending;
    button.disabled = false;
  });
}
function setWaitRow(row, on) {
  if (row) row.hidden = !on;
}
function withFormPending(form, promise, waitRow) {
  setFormBusy(form, true);
  setWaitRow(waitRow, true);
  return Promise.resolve(promise).finally(function () {
    setFormBusy(form, false);
    setWaitRow(waitRow, false);
  });
}
function postFormJSON(form, url, body, waitRow) {
  return withFormPending(form, postJSON(url, body), waitRow);
}
function syncFormPending() {
  document.querySelectorAll('form[data-pending="1"]').forEach(lockFormButtons);
}
document.addEventListener('submit', function (ev) {
  if (ev.target.dataset.pending === '1') {
    ev.preventDefault();
    ev.stopImmediatePropagation();
  }
}, true);
async function postJSON(url, body) {
  var r = await fetch(url, {method:'POST', headers:{'Content-Type':'application/json'}, body: JSON.stringify(body)});
  var t = await r.text();
  if (!r.ok) throw new Error(t || r.statusText);
  return t;
}
async function postBotStream(body, onText) {
  var r = await fetch('/bot', {method:'POST', headers:{'Content-Type':'application/json', 'Accept':'application/x-ndjson'}, body: JSON.stringify(body)});
  if (!r.ok) { var message = await r.text(); throw new Error(message || r.statusText); }
  if (!r.body || !r.body.getReader) throw new Error('streaming is not supported by this browser');
  var reader = r.body.getReader();
  var decoder = new TextDecoder();
  var pending = '';
  var finalText = '';
  var finished = false;
  function readLine(line) {
    if (!line) return;
    var event = JSON.parse(line);
    if (event.error) throw new Error(event.error);
    if (typeof event.text === 'string') { finalText = event.text; onText(finalText); }
    if (event.done) finished = true;
  }
  while (true) {
    var part = await reader.read();
    pending += decoder.decode(part.value || new Uint8Array(), {stream: !part.done});
    var newline;
    while ((newline = pending.indexOf('\n')) >= 0) {
      readLine(pending.slice(0, newline));
      pending = pending.slice(newline + 1);
    }
    if (part.done) break;
  }
  if (pending) readLine(pending);
  if (!finished) throw new Error('bot stream ended before completion');
  return finalText;
}
const activeCommunityKey = 'f2f-active-community';
function readActiveCommunity() {
  try { return sessionStorage.getItem(activeCommunityKey) || ''; } catch (e) { return ''; }
}
function writeActiveCommunity(cid) {
  try {
    if (cid) sessionStorage.setItem(activeCommunityKey, cid);
    else sessionStorage.removeItem(activeCommunityKey);
  } catch (e) {}
}
function syncSelect(sel, items, withAll) {
  var sig = JSON.stringify(items) + (withAll ? ':all' : '');
  if (sel.dataset.sig === sig) return;
  var hadOptions = sel.options.length > 0;
  var prev = sel.value;
  // On the first paint after a reload, restore the community instead of
  // letting the browser choose the first option. Later paints keep the
  // current selection and only fall back when it is no longer available.
  if (sel.id === 'ctx-community' && !sel.dataset.sig) {
    var remembered = readActiveCommunity();
    if (remembered) prev = remembered;
  }
  sel.innerHTML = '';
  if (withAll) {
    var empty = document.createElement('option');
    empty.value = '';
    empty.textContent = T.browse_all;
    sel.appendChild(empty);
  }
  items.forEach(function (it) {
    var o = document.createElement('option');
    o.value = it.value;
    o.textContent = it.label;
    sel.appendChild(o);
  });
  var values = Array.prototype.map.call(sel.options, function (o) { return o.value; });
  if (values.indexOf(prev) >= 0) sel.value = prev;
  if (sel.id === 'ctx-community' && (items.length > 0 || hadOptions)) writeActiveCommunity(sel.value);
  sel.dataset.sig = sig;
}
function paintBanner() {
  var el = document.getElementById('banner');
  var label = T.checking_server;
  var tip = '';
  var cls = 'banner wait';
  var httpStatus = state ? Number(state.server_http_status) || 0 : 0;
  if (httpStatus === 429) {
    cls = 'banner wait';
    label = T.server_rate_limited || label;
    tip = T.server_rate_limited_help || '';
  } else if (httpStatus) {
    cls = 'banner bad';
    label = String(T.server_http_error || 'Server HTTP error').replace('{status}', String(httpStatus));
    tip = String(T.server_http_error_help || '').replace('{status}', String(httpStatus));
  } else if (state && state.server_checked) {
    if (state.server_ok) {
      if (state.server_incompatible) {
        cls = 'banner wait';
        label = T.server_incompatible || T.server_ok;
        tip = T.server_incompatible_help || '';
        if (state.server_version) {
          var line = String(T.server_incompatible_version || '{version}').replace('{version}', state.server_version);
          tip = tip ? tip + '\n' + line : line;
        }
      } else {
        cls = 'banner ok';
        label = T.server_ok;
        tip = T.server_ok_help;
      }
    } else {
      cls = 'banner bad';
      label = T.server_down;
      tip = T.server_down_help;
    }
  }
  var sig = cls + '\n' + label + '\n' + tip;
  if (el.dataset.sig === sig) return;
  el.dataset.sig = sig;
  el.className = cls;
  el.innerHTML = '';
  var strong = document.createElement('strong');
  strong.textContent = label;
  strong.dataset.tip = label;
  el.appendChild(strong);
  if (tip) {
    var btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'info';
    btn.textContent = 'i';
    btn.dataset.tip = tip;
    btn.setAttribute('aria-label', tip);
    el.appendChild(btn);
  }
}
function peerName(id, community) {
  if (typeof community === 'undefined') community = currentCommunity();
  if (!state || !state.peers || !community) return '';
  var list = state.peers[community] || [];
  for (var j = 0; j < list.length; j++) {
    if (list[j].peer_id === id && list[j].name) return list[j].name;
  }
  return '';
}
function profileOf(id, community) {
  if (typeof community === 'undefined') community = currentCommunity();
  if (!state || !state.profiles || !community) return null;
  var byPeer = state.profiles[community] || {};
  return byPeer[id] || null;
}
function profileDescription(id, community) {
  var prof = profileOf(id, community);
  return prof && prof.description ? prof.description : '';
}
function isBotPeer(id) {
  return id === 'bot' || !!(state && state.bot_peer && id === state.bot_peer);
}
function authorName(id, stored, community) {
  if (!state) return short(id);
  if (isBotPeer(id)) return T.bot;
  if (stored) return stored;
  if (id === state.self) return state.nickname || T.you;
  var prof = profileOf(id, community);
  if (prof && prof.name) return prof.name;
  return peerName(id, community) || short(id);
}
function initials(id) {
  var name = String(id || '').replace(/\s+/g, ' ').trim();
  var parts = name.split(' ');
  var letters = parts.length > 1 ? parts[0].charAt(0) + parts[1].charAt(0) : name.slice(0, 2);
  return letters.toUpperCase();
}
function avatarHue(id) {
  var n = 0;
  id = String(id || '');
  for (var i = 0; i < id.length; i++) n = (n * 33 + id.charCodeAt(i)) >>> 0;
  return n % 360;
}
function imageSrc(url) {
  url = String(url || '');
  if (url.indexOf('data:image/') !== 0) return '';
  if (/["'<>]/.test(url)) return '';
  return url;
}
function avatarMarkup(id, stored, community) {
  var src = '';
  if (isBotPeer(id)) src = imageSrc(state && state.bot_avatar);
  else if (state && id === state.self) src = imageSrc(state.avatar);
  else {
    var prof = profileOf(id, community);
    if (prof) src = imageSrc(prof.avatar);
  }
  if (src) return '<img class="avatar" alt="" src="' + src + '">';
  var hue = avatarHue(id);
  return '<span class="avatar" style="background:hsl(' + hue + ' 55% 82%)" aria-hidden="true">' + esc(initials(authorName(id, stored, community))) + '</span>';
}
function renderInline(s) {
  var saved = [];
  function keep(html) {
    saved.push(html);
    return '\uE000' + (saved.length - 1) + '\uE001';
  }
  var tick = String.fromCharCode(96);
  s = esc(s);
  s = s.replace(new RegExp(tick + '([^' + tick + '\\n]+)' + tick, 'g'), function (_, c) {
    return keep('<code>' + c + '</code>');
  });
  s = s.replace(/\[([^\]\n]+)\]\((https?:\/\/[^\s)]+)\)/g, function (_, label, url) {
    return keep('<a href="' + url + '" rel="noopener noreferrer" target="_blank">' + label + '</a>');
  });
  s = s.replace(/(^|[\s(])(https?:\/\/[^\s<]+)/g, function (_, pre, url) {
    var clean = url.replace(/[.,;:!?)]+$/, '');
    return pre + keep('<a href="' + clean + '" rel="noopener noreferrer" target="_blank">' + clean + '</a>') + url.slice(clean.length);
  });
  s = s.replace(/\*\*\*([^*\n]+)\*\*\*/g, '<strong><em>$1</em></strong>');
  s = s.replace(/\*\*([^*\n]+)\*\*/g, '<strong>$1</strong>');
  s = s.replace(/__([^_\n]+)__/g, '<u>$1</u>');
  s = s.replace(/~~([^~\n]+)~~/g, '<s>$1</s>');
  s = s.replace(/\|\|([^|\n]+)\|\|/g, function (_, inner) {
    return '<span class="spoiler" title="' + esc(T.fmt_spoiler || '') + '">' + inner + '</span>';
  });
  s = s.replace(/(^|[\s(])\*([^*\n]+)\*(?![\w*])/g, '$1<em>$2</em>');
  s = s.replace(/(^|[\s(])_([^_\n]+)_(?![\w_])/g, '$1<em>$2</em>');
  s = applyEmoticons(s);
  // The assistant sometimes writes a literal br. Only that tag becomes a break.
  // Code spans are already set aside, so a br inside them stays visible text.
  // Any other tag stays escaped.
  s = s.replace(/&lt;br\s*\/?&gt;/gi, '<br>');
  s = s.replace(/\uE000(\d+)\uE001/g, function (_, i) { return saved[Number(i)]; });
  return s;
}
// isHeading is a markdown title line, from one hash to six.
// Chats, the wall, and the guides use the same levels.
function isHeading(line) {
  return /^(#{1,6}) \S/.test(line);
}
// isRule is a horizontal rule: a line of only dashes, stars, or underscores.
// Spaces may sit between the marks. A table dash row keeps its pipes, so it is not a rule.
function isRule(line) {
  return /^ {0,3}(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$/.test(String(line || ''));
}
// isEqualsLine is a markdown setext underline, or a rule when it stands alone.
// Three or more '=' only. Spaces may sit before or after, not between the marks.
function isEqualsLine(line) {
  return /^ {0,3}={3,}[ \t]*$/.test(String(line || ''));
}
// splitTableRow cuts one pipe row into cells. A pipe inside inline code,
// or a backslash-escaped pipe, stays in the cell. The outer pipes are optional.
function splitTableRow(line) {
  var t = String(line || '').trim();
  if (t.charAt(0) === '|') t = t.slice(1);
  if (t.charAt(t.length - 1) === '|') t = t.slice(0, -1);
  var cells = [];
  var cur = '';
  var code = false;
  var tick = String.fromCharCode(96);
  for (var k = 0; k < t.length; k++) {
    var ch = t.charAt(k);
    if (ch === tick) code = !code;
    if (ch === '|' && !code && t.charAt(k - 1) !== '\\') {
      cells.push(cur.trim());
      cur = '';
      continue;
    }
    if (ch === '\\' && t.charAt(k + 1) === '|') { cur += '|'; k++; continue; }
    cur += ch;
  }
  cells.push(cur.trim());
  return cells;
}
// isTableSep is the dash row under a header. Each cell is three dashes or
// more, with an optional colon on either side for alignment.
function isTableSep(line) {
  if (String(line).indexOf('-') < 0) return false;
  var cells = splitTableRow(line);
  if (cells.length < 2) return false;
  for (var c = 0; c < cells.length; c++) {
    if (!/^:?-{3,}:?$/.test(cells[c])) return false;
  }
  return true;
}
// isTableStart is a header row followed by that dash row.
// Chats and the wall use it, the same way the guides do.
function isTableStart(lines, i) {
  if (i + 1 >= lines.length) return false;
  if (lines[i].indexOf('|') < 0 || !isTableSep(lines[i + 1])) return false;
  return splitTableRow(lines[i]).length >= 2;
}
function tableAlignClass(cell) {
  var left = cell.charAt(0) === ':';
  var right = cell.charAt(cell.length - 1) === ':';
  if (left && right) return ' class="c"';
  if (right) return ' class="r"';
  return '';
}
function renderBlocks(text) {
  var lines = String(text || '').split('\n');
  var out = [];
  var i = 0;
  // follow is true only when the previous block is a paragraph with no blank line after it.
  // An equals line then turns that paragraph into a level-1 title. Otherwise it is a rule.
  var follow = false;
  while (i < lines.length) {
    if (isEqualsLine(lines[i])) {
      var prev = out.length ? out[out.length - 1] : '';
      if (follow && prev.indexOf('<p>') === 0 && prev.slice(-4) === '</p>') {
        out[out.length - 1] = '<h1>' + prev.slice(3, -4) + '</h1>';
      } else {
        out.push('<hr>');
      }
      follow = false;
      i++;
      continue;
    }
    if (isHeading(lines[i])) {
      var marks = lines[i].match(/^(#{1,6}) /)[1].length;
      out.push('<h' + marks + '>' + renderInline(lines[i].replace(/^#{1,6} /, '')) + '</h' + marks + '>');
      follow = false;
      i++;
      continue;
    }
    if (isRule(lines[i])) {
      out.push('<hr>');
      follow = false;
      i++;
      continue;
    }
    if (lines[i].indexOf('> ') === 0 || lines[i] === '>') {
      var quoted = [];
      while (i < lines.length && (lines[i].indexOf('> ') === 0 || lines[i] === '>')) {
        quoted.push(lines[i] === '>' ? '' : lines[i].slice(2));
        i++;
      }
      out.push('<blockquote>' + renderInline(quoted.join('\n')).replace(/\n/g, '<br>') + '</blockquote>');
      follow = false;
      continue;
    }
    if (/^[-*] /.test(lines[i])) {
      var items = [];
      while (i < lines.length && /^[-*] /.test(lines[i])) {
        items.push('<li>' + renderInline(lines[i].slice(2)) + '</li>');
        i++;
      }
      out.push('<ul>' + items.join('') + '</ul>');
      follow = false;
      continue;
    }
    if (/^\d+\. /.test(lines[i])) {
      var nums = [];
      while (i < lines.length && /^\d+\. /.test(lines[i])) {
        nums.push('<li>' + renderInline(lines[i].replace(/^\d+\. /, '')) + '</li>');
        i++;
      }
      out.push('<ol>' + nums.join('') + '</ol>');
      follow = false;
      continue;
    }
    if (isTableStart(lines, i)) {
      var align = splitTableRow(lines[i + 1]).map(tableAlignClass);
      var rows = [splitTableRow(lines[i])];
      i += 2;
      while (i < lines.length && lines[i] !== '' && lines[i].indexOf('|') >= 0 && !isTableSep(lines[i]) && !isHeading(lines[i]) && !isRule(lines[i]) && !isEqualsLine(lines[i]) && !isTableStart(lines, i)) {
        rows.push(splitTableRow(lines[i]));
        i++;
      }
      var table = '<table><thead><tr>';
      for (var c = 0; c < rows[0].length; c++) {
        table += '<th' + (align[c] || '') + '>' + renderInline(rows[0][c]) + '</th>';
      }
      table += '</tr></thead><tbody>';
      for (var r = 1; r < rows.length; r++) {
        table += '<tr>';
        for (var c2 = 0; c2 < rows[r].length; c2++) {
          table += '<td' + (align[c2] || '') + '>' + renderInline(rows[r][c2]) + '</td>';
        }
        table += '</tr>';
      }
      table += '</tbody></table>';
      out.push(table);
      follow = false;
      continue;
    }
    if (lines[i] === '') { follow = false; i++; continue; }
    var para = [];
    while (i < lines.length && lines[i] !== '' && lines[i].indexOf('> ') !== 0 && lines[i] !== '>' && !/^[-*] /.test(lines[i]) && !/^\d+\. /.test(lines[i]) && !isHeading(lines[i]) && !isRule(lines[i]) && !isEqualsLine(lines[i]) && !isTableStart(lines, i)) {
      para.push(lines[i]);
      i++;
    }
    if (para.length) {
      out.push('<p>' + renderInline(para.join('\n')).replace(/\n/g, '<br>') + '</p>');
      follow = true;
    }
  }
  return out.join('');
}
// codeLang keeps the first word of a fence info string (go, python, js).
// Aliases share one keyword list. text and markdown stay uncolored.
function codeLang(info) {
  info = String(info || '').toLowerCase();
  var name = '';
  for (var i = 0; i < info.length; i++) {
    var c = info.charAt(i);
    var ok = (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c === '_' || c === '+' || c === '#';
    if (!ok) { if (name) break; continue; }
    name += c;
  }
  var alias = {
    golang: 'go', javascript: 'js', jsx: 'js', node: 'js', typescript: 'ts', tsx: 'ts',
    python: 'py', py: 'py', shell: 'sh', bash: 'sh', zsh: 'sh', sh: 'sh',
    rust: 'rs', rs: 'rs', 'c++': 'cpp', cc: 'cpp', cxx: 'cpp', hpp: 'cpp', h: 'c', 'c#': 'cs', csharp: 'cs', ruby: 'rb',
    yaml: 'yml', yml: 'yml', html: 'html', xml: 'xml', svg: 'xml',
    md: 'md', markdown: 'md', text: 'txt', plaintext: 'txt', txt: 'txt'
  };
  return alias[name] || name;
}
var codeWords = {
  go: 'break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var true false nil iota',
  js: 'async await break case catch class const continue debugger default delete do else export extends finally for from function if import in instanceof let new of return static super switch this throw try typeof var void while with yield true false null undefined',
  ts: 'type interface public private protected implements readonly abstract enum namespace declare as is keyof infer',
  py: 'and as assert async await break class continue def del elif else except False finally for from global if import in is lambda None nonlocal not or pass raise return True try while with yield',
  sh: 'if then else elif fi case esac for while until do done in function select time',
  rs: 'as async await break const continue crate dyn else enum extern false fn for if impl in let loop match mod move mut pub ref return self Self static struct super trait true type unsafe use where while',
  c: 'auto break case char const continue default do double else enum extern float for goto if inline int long register return short signed sizeof static struct switch typedef union unsigned void volatile while',
  cpp: 'class namespace template typename public private protected virtual new delete this true false nullptr using try catch throw',
  java: 'abstract assert boolean break byte case catch char class const continue default do double else enum extends final finally float for goto if implements import instanceof int interface long native new package private protected public return short static super switch synchronized this throw throws transient try void volatile while true false null',
  cs: 'abstract as base bool break case catch char class const continue default do else enum false finally for foreach goto if in int interface internal is lock long namespace new null object out override private protected public readonly ref return sealed short static string struct switch this throw true try typeof using virtual void while',
  sql: 'select from where and or not insert into values update set delete join left right inner outer on group by order having limit offset as create table drop alter index primary key null is in like between distinct union all exists case when then else end begin commit rollback',
  php: 'abstract array as break case catch class clone const continue default do echo else elseif empty extends final finally fn for foreach function global if implements include interface isset namespace new private protected public require return static switch throw trait try use var while yield true false null',
  json: 'true false null'
};
var codeKeywordSet = null;
function codeKeywords(lang) {
  if (!codeKeywordSet) {
    codeKeywordSet = {};
    Object.keys(codeWords).forEach(function (name) {
      var set = {};
      codeWords[name].split(' ').forEach(function (w) { if (w) set[w] = 1; });
      codeKeywordSet[name] = set;
    });
    Object.keys(codeKeywordSet.js).forEach(function (w) { codeKeywordSet.ts[w] = 1; });
    Object.keys(codeKeywordSet.c).forEach(function (w) { codeKeywordSet.cpp[w] = 1; });
  }
  return codeKeywordSet[lang] || null;
}
// codeComments picks which comment marks belong to this language.
// An unknown language accepts both // and #, so a shell or a script still colors.
function codeComments(lang) {
  if (lang === 'txt' || lang === 'md' || lang === 'json') return { slash: false, hash: false, block: false, dash: false, html: false };
  if (lang === 'py' || lang === 'sh' || lang === 'yml' || lang === 'rb' || lang === 'toml') return { slash: false, hash: true, block: false, dash: false, html: false };
  if (lang === 'sql') return { slash: false, hash: true, block: true, dash: true, html: false };
  if (lang === 'lua') return { slash: false, hash: false, block: false, dash: true, html: false };
  if (lang === 'php') return { slash: true, hash: true, block: true, dash: false, html: false };
  if (lang === 'html' || lang === 'xml') return { slash: false, hash: false, block: false, dash: false, html: true };
  if (lang === 'css') return { slash: false, hash: false, block: true, dash: false, html: false };
  if (!lang) return { slash: true, hash: true, block: true, dash: false, html: false };
  return { slash: true, hash: false, block: true, dash: false, html: false };
}
function isIdentChar(c) {
  return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c === '_' || c === '$';
}
function isIdentCont(c) {
  return isIdentChar(c) || (c >= '0' && c <= '9');
}
function isDigitChar(c) { return c >= '0' && c <= '9'; }
function isHexChar(c) {
  return isDigitChar(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F');
}
// highlightCode colors one fenced block. Spans are display-only: the copy
// button reads textContent, so the clipboard stays the original source.
// Past codeColorCap characters the rest stays plain, so a huge block cannot
// stall the redraw that runs every two seconds.
var codeColorCap = 16000;
function highlightCode(code, info) {
  code = String(code == null ? '' : code);
  var lang = codeLang(info);
  if (lang === 'txt' || lang === 'md') return esc(code);
  var cap = codeColorCap;
  var tail = '';
  if (code.length > cap) {
    if (code.charCodeAt(cap - 1) >= 0xD800 && code.charCodeAt(cap - 1) <= 0xDBFF) cap--;
    tail = code.slice(cap);
    code = code.slice(0, cap);
  }
  var mode = codeComments(lang);
  var keys = codeKeywords(lang);
  var tick = String.fromCharCode(96);
  var out = [];
  var i = 0;
  var n = code.length;
  function paintUntil(end, cls) {
    out.push('<span class="' + cls + '">' + esc(code.slice(i, end)) + '</span>');
    i = end;
  }
  function lineEnd() {
    var j = code.indexOf('\n', i);
    return j < 0 ? n : j;
  }
  while (i < n) {
    var c = code.charAt(i);
    var two = code.slice(i, i + 2);
    if (mode.html && code.slice(i, i + 4) === '<!--') {
      var end = code.indexOf('-->', i + 4);
      paintUntil(end < 0 ? n : end + 3, 'tok-c');
      continue;
    }
    if (mode.block && two === '/*') {
      var bend = code.indexOf('*/', i + 2);
      paintUntil(bend < 0 ? n : bend + 2, 'tok-c');
      continue;
    }
    if (mode.slash && two === '//') { paintUntil(lineEnd(), 'tok-c'); continue; }
    if (mode.dash && two === '--') { paintUntil(lineEnd(), 'tok-c'); continue; }
    if (mode.hash && c === '#') { paintUntil(lineEnd(), 'tok-c'); continue; }
    if (lang === 'css' && c === '#' && isHexChar(code.charAt(i + 1))) {
      var hj = i + 1;
      while (isHexChar(code.charAt(hj))) hj++;
      paintUntil(hj, 'tok-n');
      continue;
    }
    var quote = '';
    var allowEsc = true;
    if (lang === 'py' && code.slice(i, i + 3) === '"""') quote = '"""';
    else if (lang === 'py' && code.slice(i, i + 3) === "'''") quote = "'''";
    else if (c === '"') quote = '"';
    else if (c === "'" && lang !== 'json') { quote = "'"; allowEsc = lang !== 'sh'; }
    else if (c === tick && lang !== 'json' && lang !== 'py' && lang !== 'yml' && lang !== 'sql' && lang !== 'css' && lang !== 'html' && lang !== 'xml') {
      quote = tick;
      allowEsc = lang !== 'go';
    }
    if (quote) {
      var j = i + quote.length;
      while (j < n) {
        if (allowEsc && code.charAt(j) === '\\') { j += 2; continue; }
        if (code.slice(j, j + quote.length) === quote) { j += quote.length; break; }
        j++;
      }
      var cls = 'tok-s';
      if (lang === 'json' || lang === 'yml') {
        var k = j;
        while (code.charAt(k) === ' ' || code.charAt(k) === '\t') k++;
        if (code.charAt(k) === ':') cls = 'tok-k';
      }
      paintUntil(j, cls);
      continue;
    }
    if (c === '@' && isIdentChar(code.charAt(i + 1)) && (lang === 'css' || lang === 'py' || lang === 'java' || lang === 'rs')) {
      var aj = i + 1;
      while (aj < n && isIdentCont(code.charAt(aj))) aj++;
      paintUntil(aj, 'tok-k');
      continue;
    }
    if (isDigitChar(c) || (c === '.' && isDigitChar(code.charAt(i + 1)))) {
      var nj = i;
      if (code.charAt(nj) === '0' && (code.charAt(nj + 1) === 'x' || code.charAt(nj + 1) === 'X') && isHexChar(code.charAt(nj + 2))) {
        nj += 2;
        while (isHexChar(code.charAt(nj))) nj++;
      } else {
        while (isDigitChar(code.charAt(nj))) nj++;
        if (code.charAt(nj) === '.' && isDigitChar(code.charAt(nj + 1))) {
          nj++;
          while (isDigitChar(code.charAt(nj))) nj++;
        }
        if (code.charAt(nj) === 'e' || code.charAt(nj) === 'E') {
          var ek = nj + 1;
          if (code.charAt(ek) === '+' || code.charAt(ek) === '-') ek++;
          if (isDigitChar(code.charAt(ek))) {
            nj = ek;
            while (isDigitChar(code.charAt(nj))) nj++;
          }
        }
      }
      paintUntil(nj, 'tok-n');
      continue;
    }
    if (isIdentChar(c)) {
      var wj = i + 1;
      while (wj < n && isIdentCont(code.charAt(wj))) wj++;
      var word = code.slice(i, wj);
      var ak = wj;
      while (code.charAt(ak) === ' ' || code.charAt(ak) === '\t') ak++;
      var wcls = '';
      if ((lang === 'css' || lang === 'yml') && code.charAt(ak) === ':' && code.charAt(ak + 1) !== ':' && code.charAt(ak + 1) !== '/') wcls = 'tok-k';
      else if (keys && keys[lang === 'sql' ? word.toLowerCase() : word]) wcls = 'tok-k';
      if (wcls) paintUntil(wj, wcls);
      else { out.push(esc(word)); i = wj; }
      continue;
    }
    if ((lang === 'html' || lang === 'xml') && c === '<' && (isIdentChar(code.charAt(i + 1)) || code.charAt(i + 1) === '/' || code.charAt(i + 1) === '!')) {
      out.push(esc('<'));
      i++;
      if (code.charAt(i) === '/') { out.push(esc('/')); i++; }
      var ts = i;
      while (i < n && (isIdentCont(code.charAt(i)) || code.charAt(i) === ':' || code.charAt(i) === '-')) i++;
      if (i > ts) out.push('<span class="tok-t">' + esc(code.slice(ts, i)) + '</span>');
      continue;
    }
    out.push(esc(c));
    i++;
  }
  return out.join('') + esc(tail);
}
function renderMessage(raw) {
  raw = String(raw == null ? '' : raw).replace(/\r\n/g, '\n');
  var fence = String.fromCharCode(96, 96, 96);
  var parts = raw.split(fence);
  var html = '';
  for (var i = 0; i < parts.length; i++) {
    if (i % 2 === 1) {
      var chunk = parts[i];
      var info = '';
      var nl = chunk.indexOf('\n');
      if (nl >= 0) {
        info = chunk.slice(0, nl).trim();
        chunk = chunk.slice(nl + 1);
      }
      if (chunk.charAt(chunk.length - 1) === '\n') chunk = chunk.slice(0, -1);
      html += '<pre class="code"><button type="button" class="ghost copy-code" data-copy="code">' + esc(T.copy_code || '') + '</button><code>' + highlightCode(chunk, info) + '</code></pre>';
    } else if (parts[i]) {
      html += renderBlocks(parts[i]);
    }
  }
  return html;
}
// composerText is the message field of a chat or wall form.
// It has no name and no id, so the browser has nothing to file under its form history.
function composerText(form) {
  return form.querySelector('.composer-text');
}
// keepComposerFocus puts the caret back in a chat field after a send.
// Private chat and the room use it. The wall is a separate form.
// The browser moves focus to the send button after the submit event returns,
// so the field is focused again on the next turn.
function keepComposerFocus(field) {
  function place() {
    if (!field || field.disabled) return;
    var form = field.form;
    if (form && form.hidden) return;
    field.focus();
  }
  place();
  setTimeout(place, 0);
}
function wallTextarea() {
  return composerText(document.getElementById('form-wall'));
}
// insertTable writes a markdown table into the wall composer.
// With no selection it inserts two columns and one body row.
// Selected lines become rows: the first is the header, a pipe or a tab splits cells.
// At most 20 rows and 8 columns, so a huge paste cannot fill the post.
// A pipe inside a cell is escaped. The stored text stays markdown.
function insertTable(el) {
  var maxRows = 20;
  var maxCols = 8;
  var start = el.selectionStart, end = el.selectionEnd;
  var sel = el.value.slice(start, end).replace(/\r\n/g, '\n');
  var lines = String(sel).split('\n');
  var rows = [];
  var rest = [];
  var saw = false;
  if (String(sel).trim()) {
    var skipSep = lines.length > 1 && isTableSep(lines[1]);
    for (var n = 0; n < lines.length; n++) {
      if (skipSep && n === 1) continue;
      if (!saw && !lines[n].trim()) continue;
      saw = true;
      if (rows.length >= maxRows) { rest.push(lines[n]); continue; }
      var cells;
      if (lines[n].indexOf('|') >= 0) cells = splitTableRow(lines[n]);
      else if (lines[n].indexOf('\t') >= 0) cells = lines[n].split('\t');
      else cells = [lines[n].trim()];
      if (cells.length > maxCols) cells = cells.slice(0, maxCols);
      rows.push(cells);
    }
  }
  if (!rows.length) rows = [['', ''], ['', '']];
  else if (rows.length === 1) rows.push(['', '']);
  var width = 2;
  for (var r = 0; r < rows.length; r++) if (rows[r].length > width) width = rows[r].length;
  if (width > maxCols) width = maxCols;
  function cellText(value) {
    return String(value || '').replace(/\|/g, '\\|').replace(/\n/g, ' ');
  }
  function rowLine(cells, dashes) {
    var out = [];
    for (var c = 0; c < width; c++) out.push(dashes ? '---' : cellText(cells[c]));
    return '| ' + out.join(' | ') + ' |';
  }
  var block = [rowLine(rows[0], false), rowLine([], true)];
  for (var i = 1; i < rows.length; i++) block.push(rowLine(rows[i], false));
  if (rest.length) block.push(rest.join('\n'));
  var text = block.join('\n');
  var before = el.value.slice(0, start);
  var after = el.value.slice(end);
  var lead = before && before.charAt(before.length - 1) !== '\n' ? '\n' : '';
  var trail = after && after.charAt(0) !== '\n' ? '\n' : '';
  el.value = before + lead + text + trail + after;
  var caret = start + lead.length + 2;
  el.focus();
  if (!String(sel).trim()) el.setSelectionRange(caret, caret);
  else el.setSelectionRange(start + lead.length, start + lead.length + text.length);
  paintWallPreview();
}
function paintWallPreview() {
  var box = document.getElementById('wall-preview');
  var text = messageWithImage('wall', wallTextarea().value);
  if (!String(text || '').trim()) {
    box.hidden = true;
    box.innerHTML = '';
    return;
  }
  box.hidden = false;
  box.innerHTML = '<div class="meta">' + esc(T.wall_preview) + '</div><div class="text rich">' + renderWallBody(text) + '</div>';
}
function wrapSelection(el, before, after) {
  var start = el.selectionStart, end = el.selectionEnd;
  var val = el.value;
  var sel = val.slice(start, end);
  el.value = val.slice(0, start) + before + sel + after + val.slice(end);
  var from = start + before.length;
  el.focus();
  el.setSelectionRange(from, from + sel.length);
  paintWallPreview();
}
function prefixLines(el, prefix) {
  var start = el.selectionStart, end = el.selectionEnd;
  var val = el.value;
  var from = val.lastIndexOf('\n', start - 1) + 1;
  var to = val.indexOf('\n', end);
  if (to < 0) to = val.length;
  var block = val.slice(from, to).split('\n').map(function (line) {
    return line.indexOf(prefix) === 0 ? line : prefix + line;
  }).join('\n');
  el.value = val.slice(0, from) + block + val.slice(to);
  el.focus();
  el.setSelectionRange(from, from + block.length);
  paintWallPreview();
}
var emojiByName = {
  lol: '\uD83D\uDE02',
  smile: '\uD83D\uDE04',
  happy: '\uD83D\uDE00',
  grin: '\uD83D\uDE03',
  blush: '\uD83D\uDE0A',
  wink: '\uD83D\uDE09',
  heart_eyes: '\uD83D\uDE0D',
  cool: '\uD83D\uDE0E',
  think: '\uD83E\uDD14',
  sad: '\uD83D\uDE22',
  angry: '\uD83D\uDE21',
  thumbsup: '\uD83D\uDC4D',
  thumbsdown: '\uD83D\uDC4E',
  clap: '\uD83D\uDC4F',
  pray: '\uD83D\uDE4F',
  party: '\uD83C\uDF89',
  heart: '\u2764\uFE0F',
  fire: '\uD83D\uDD25',
  ok: '\u2705',
  no: '\u274C'
};
function applyEmoticons(s) {
  s = s.replace(/(^|[\s(]):([a-z0-9_]+):(?=$|[\s.,!?;)])/g, function (all, pre, name) {
    return emojiByName[name] ? pre + emojiByName[name] : all;
  });
  var pairs = [
    [":'-(", "\uD83D\uDE22"],
    [":'(", "\uD83D\uDE22"],
    [":-)", "\uD83D\uDE0A"],
    [":)", "\uD83D\uDE0A"],
    [":-D", "\uD83D\uDE00"],
    [":D", "\uD83D\uDE00"],
    [";-)", "\uD83D\uDE09"],
    [";)", "\uD83D\uDE09"],
    [":-(", "\uD83D\uDE22"],
    [":(", "\uD83D\uDE22"],
    [":-P", "\uD83D\uDE1B"],
    [":P", "\uD83D\uDE1B"],
    [":-p", "\uD83D\uDE1B"],
    [":p", "\uD83D\uDE1B"],
    [":-O", "\uD83D\uDE2E"],
    [":O", "\uD83D\uDE2E"],
    [":o", "\uD83D\uDE2E"],
    ["xD", "\uD83D\uDE06"],
    ["XD", "\uD83D\uDE06"],
    ["&lt;3", "\u2764\uFE0F"]
  ];
  for (var i = 0; i < pairs.length; i++) {
    var token = pairs[i][0].replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    s = s.replace(new RegExp('(^|[\\s(])' + token + '(?=$|[\\s.,!?;])', 'g'), '$1' + pairs[i][1]);
  }
  return s;
}
function splitImages(raw) {
  var re = /\[\[img:(data:image\/(?:jpeg|png);base64,[A-Za-z0-9+/=]+)\]\]/g;
  var out = [];
  var last = 0;
  var m;
  raw = String(raw == null ? '' : raw);
  while ((m = re.exec(raw))) {
    if (m.index > last) out.push({kind: 'text', value: raw.slice(last, m.index)});
    out.push({kind: 'img', value: m[1]});
    last = m.index + m[0].length;
  }
  if (last < raw.length) out.push({kind: 'text', value: raw.slice(last)});
  if (!out.length) out.push({kind: 'text', value: raw});
  return out;
}
function imageTag(src) {
  return '<img class="msg-img" alt="' + esc(T.msg_image_alt || '') + '" src="' + src + '">';
}
// renderChatBody formats one chat or wall message.
// Images stay images. The remaining text uses the same marks as the guides:
// titles, lists, tables, quotes, code, links, and a line of dashes as a rule.
function renderChatBody(raw) {
  return splitImages(raw).map(function (p) {
    if (p.kind === 'img') return imageTag(p.value);
    return renderMessage(p.value);
  }).join('');
}
function renderWallBody(raw) {
  return renderChatBody(raw);
}
var pendingImage = {pm: '', room: '', wall: ''};
function messageWithImage(which, text) {
  text = String(text || '').replace(/\s+$/, '');
  var img = pendingImage[which];
  if (!img) return text;
  var marker = '[[img:' + img + ']]';
  return text ? text + '\n' + marker : marker;
}
function clearPending(which) {
  pendingImage[which] = '';
  var img = document.getElementById(which + '-image-preview');
  if (img) { img.removeAttribute('src'); img.hidden = true; }
  var note = document.getElementById(which + '-image-note');
  if (note) note.textContent = '';
  var clear = document.getElementById(which + '-image-clear');
  if (clear) clear.hidden = true;
  if (which === 'wall') paintWallPreview();
}
function prepareImage(which, file) {
  var note = document.getElementById(which + '-image-note');
  if (!file) return;
  if (file.size > 8 * 1024 * 1024) { note.textContent = T.image_too_big; return; }
  note.textContent = T.image_working;
  fetch('/prepare-image', {method: 'POST', body: file}).then(function (r) {
    return r.text().then(function (t) {
      if (!r.ok) throw new Error(t || r.statusText);
      return JSON.parse(t);
    });
  }).then(function (d) {
    if (!d.data_url || !/^data:image\/(jpeg|png);base64,/.test(d.data_url)) throw new Error(T.image_rejected);
    pendingImage[which] = d.data_url;
    var img = document.getElementById(which + '-image-preview');
    img.src = d.data_url;
    img.alt = T.msg_image_alt || '';
    img.hidden = false;
    note.textContent = T.image_ready;
    document.getElementById(which + '-image-clear').hidden = false;
    if (which === 'wall') paintWallPreview();
  }).catch(function (e) { note.textContent = e.message || T.image_rejected; });
}
function bindImage(which) {
  var file = document.getElementById(which + '-file');
  document.getElementById(which + '-image').addEventListener('click', function () { file.click(); });
  file.addEventListener('change', function () {
    var f = file.files && file.files[0];
    file.value = '';
    if (f) prepareImage(which, f);
  });
  document.getElementById(which + '-image-clear').addEventListener('click', function () { clearPending(which); });
}
// chatCopySource is the text a message Copy button writes to the clipboard.
// Image payloads stay out: the marker is only for display and can be large.
function chatCopySource(raw) {
  var parts = splitImages(raw);
  var bits = [];
  for (var i = 0; i < parts.length; i++) {
    if (parts[i].kind === 'text') bits.push(parts[i].value);
  }
  return bits.join('');
}
// deliveryMark is the wall sync pill beside a chat message.
// Pending is amber, delivered is green, and expired is red.
// The words stay in the tooltip.
function deliveryMark(status) {
  if (!status) return '';
  var st = '';
  if (status === 'delivered') st = 'ok';
  else if (status === 'pending') st = 'wait';
  else if (status === 'expired') st = 'off';
  var tip = T['delivery_' + status] || '';
  return '<span class="delivery-status' + (st ? ' ' + st : '') + '" role="img" data-tip="' + esc(tip) + '" aria-label="' + esc(tip) + '"></span>';
}
function fillMessages(el, msgs, emptyText) {
  var near = el.scrollHeight - el.scrollTop - el.clientHeight < 48;
  if (botLive && botLive.text && el.id === 'pm-messages' && selectedPM === 'bot' && botLive.community === currentCommunity()) {
    msgs = (msgs || []).slice();
    msgs.push({from: 'bot', text: botLive.text, ts: 0, streaming: true});
  }
  if (!msgs || !msgs.length) {
    el.innerHTML = '<p class="help">' + esc(emptyText) + '</p>';
    return;
  }
  el.innerHTML = msgs.map(function (m) {
    var when = m.ts ? new Date(m.ts * 1000).toLocaleString() : '';
    var stamp = when ? '<time>' + esc(when) + '</time>' : '';
    var src = chatCopySource(m.text);
    var delivery = deliveryMark(m.delivery_status);
    var copy = '';
    if (String(src).trim()) {
      copy = '<button type="button" class="ghost copy-msg" data-copy="msg">' + esc(T.copy_msg || '') + '</button><textarea class="copy-src" hidden readonly>' + esc(src) + '</textarea>';
    }
    var body = '<div class="text rich">' + renderChatBody(m.text) + '</div>';
    var community = m.community_id || currentCommunity();
    return '<div class="msg' + (m.streaming ? ' bot-streaming' : '') + '">' + avatarMarkup(m.from, '', community) + '<div class="body"><div class="msg-head"><div class="who"><span>' + esc(authorName(m.from, '', community)) + '</span>' + hostileMark(null, m.from, community) + stamp + '</div>' + delivery + copy + '</div>' + body + '</div></div>';
  }).join('');
  if (near) el.scrollTop = el.scrollHeight;
}
function paintBotStream() {
  if (!state || selectedPM !== 'bot') return;
  var cid = currentCommunity();
  var messages = ((state.pm && state.pm.bot) || []).filter(function (m) {
    return (m.community_id || '') === (cid || '');
  });
  fillMessages(document.getElementById('pm-messages'), messages, T.empty_pm);
}
// legacyCopy selects a temporary field. execCommand only copies that selection,
// and some browsers refuse navigator.clipboard outside a secure context.
function legacyCopy(text) {
  var ta = document.createElement('textarea');
  ta.value = text;
  ta.setAttribute('readonly', '');
  ta.style.position = 'fixed';
  ta.style.top = '0';
  ta.style.left = '-9999px';
  document.body.appendChild(ta);
  ta.focus();
  ta.select();
  try { ta.setSelectionRange(0, text.length); } catch (err) {}
  var done = false;
  try { done = document.execCommand('copy'); } catch (err) { done = false; }
  document.body.removeChild(ta);
  return done;
}
function copyText(text) {
  text = String(text == null ? '' : text);
  function ok() { notice(T.copied || '', 'ok'); }
  function fail() { notice(T.copy_failed || ''); }
  if (navigator.clipboard && navigator.clipboard.writeText) {
    navigator.clipboard.writeText(text).then(ok, function () { if (legacyCopy(text)) ok(); else fail(); });
    return;
  }
  if (legacyCopy(text)) ok(); else fail();
}
document.addEventListener('click', function (ev) {
  var btn = ev.target.closest && ev.target.closest('[data-copy]');
  if (!btn) return;
  ev.preventDefault();
  if (btn.getAttribute('data-copy') === 'code') {
    var code = btn.parentNode && btn.parentNode.querySelector('code');
    copyText(code ? code.textContent : '');
    return;
  }
  var box = btn.parentNode && btn.parentNode.querySelector('textarea.copy-src');
  copyText(box ? box.value : '');
});
function isCreator() {
  var cid = currentCommunity();
  var list = (state && state.communities) || [];
  for (var i = 0; i < list.length; i++) {
    if (list[i].id === cid) return !!list[i].creator;
  }
  return false;
}
function paintWallSync(cid) {
  var dot = document.getElementById('wall-sync');
  if (!dot) return;
  if (!cid) { dot.hidden = true; return; }
  var st = (state && state.wall_sync && state.wall_sync[cid]) || 'idle';
  if (wallBusy && st === 'ok') st = 'wait';
  var key = 'wall_sync_idle';
  if (st === 'ok') key = 'wall_sync_ok';
  else if (st === 'wait') key = 'wall_sync_wait';
  else if (st === 'off') key = 'wall_sync_off';
  var tip = T[key] || '';
  dot.hidden = false;
  dot.className = 'wall-sync sync-dot' + (st === 'idle' ? '' : ' ' + st);
  dot.setAttribute('data-tip', tip);
  dot.setAttribute('aria-label', tip);
}
function paintCommunityItemSync(kind) {
  var dot = document.getElementById(kind + 's-sync');
  if (!dot) return;
  var cid = currentCommunity();
  if (!cid) { dot.hidden = true; return; }
  var byCommunity = (state && state.community_item_sync && state.community_item_sync[cid]) || {};
  var st = byCommunity[kind] || 'idle';
  if (communityItemBusy[kind] || communityItemRefreshWait[kind]) st = 'wait';
  var tip = T['community_item_sync_' + st] || '';
  dot.hidden = false;
  dot.className = 'sync-dot' + (st === 'idle' ? '' : ' ' + st);
  dot.setAttribute('data-tip', tip);
  dot.setAttribute('aria-label', tip);
}
function showWallWait(on) {
  var row = document.getElementById('wall-wait');
  if (row) row.hidden = !on;
}
function botLLM() {
  var on = !!(state && state.ollama_up);
  var tip = on ? (T.bot_llm_on || '') : (T.bot_llm_off || '');
  return '<span class="llm' + (on ? ' on' : '') + '" data-tip="' + esc(tip) + '" role="img" aria-label="' + esc(tip) + '"><i></i>' + esc(T.bot_llm_badge || 'LLM') + '</span>';
}
function incompatMark(p) {
  if (!p || !p.incompatible) return '';
  var tip = T.peer_incompatible || '';
  if (p.version) {
    var line = (T.peer_incompatible_version || '{version}').replace('{version}', p.version);
    tip = tip ? tip + '\n' + line : line;
  }
  return '<span class="incompat" data-tip="' + esc(tip) + '" role="img" aria-label="' + esc(tip) + '"><i></i>' + esc(T.peer_incompatible_badge || '') + '</span>';
}
// dirtyMark signals a peer whose announced version ends in dirty.
// The claim is unsigned: the badge explains the announcement and does not
// treat it as a proof of which program is running.
function dirtyMark(p) {
  if (!p || !p.dirty) return '';
  var tip = T.peer_dirty || '';
  return '<span class="incompat dirty" data-tip="' + esc(tip) + '" role="img" aria-label="' + esc(tip) + '"><i></i>' + esc(T.peer_dirty_badge || 'dirty') + '</span>';
}
// hostileMark signals profile text that needed reception sanitization. The
// server and PROFILE paths carry the flag locally; it is never trusted as a
// reason to skip sanitizing the text itself.
function hostileMark(p, id, community, storedHostile) {
  var prof = profileOf(id, community);
  if (!storedHostile && !(p && p.hostile) && !(prof && prof.hostile)) return '';
  var tip = T.peer_hostile || 'profil ajusté';
  var badge = T.peer_hostile_badge || 'profil ajusté';
  return '<span class="incompat hostile" data-tip="' + esc(tip) + '" role="img" aria-label="' + esc(tip) + '"><i></i>' + esc(badge) + '</span>';
}
function peopleHTML(list, selected, showModelToggle) {
  var h = '<h3>' + esc(T.participants) + '</h3>';
  var profileName = botProfile === 'expert' ? T.bot_model_expert : T.bot_model_default;
  var profileTip = botProfile === 'expert' ? T.bot_model_toggle_standard : T.bot_model_toggle_expert;
  h += '<div class="person bot-person' + (selected === 'bot' ? ' active' : '') + '"><button type="button" class="bot-avatar-pick" data-peer="bot" aria-label="' + esc(T.bot) + '">' + avatarMarkup('bot') + '</button>';
  h += '<button type="button" class="bot-name-pick" data-peer="bot"><strong>' + esc(T.bot) + '</strong></button>' + botLLM();
  if (showModelToggle && state && state.ollama_expert) {
    h += '<button type="button" class="bot-model-toggle" role="switch" aria-checked="' + (botProfile === 'expert' ? 'true' : 'false') + '" data-bot-profile="toggle" aria-label="' + esc(profileTip) + '" title="' + esc(profileTip) + '"><span class="bot-switch" aria-hidden="true"><i></i></span><span>' + esc(profileName) + '</span></button>';
  }
  h += '<small class="bot-list-hint">' + esc(T.bot_list_hint) + '</small></div>';
  var online = list.filter(function (p) { return p.connected; });
  var offline = list.filter(function (p) { return !p.connected; });
  if (!online.length) h += '<p class="help" style="padding:0 .8rem">' + esc(T.no_peers) + '</p>';
  online.forEach(function (p) {
    var id = esc(p.peer_id);
    var label = authorName(p.peer_id, '', currentCommunity());
    var description = profileDescription(p.peer_id, currentCommunity());
    h += '<div class="person' + (selected === p.peer_id ? ' active' : '') + '" data-peer="' + id + '"><button type="button" class="pick" data-peer="' + id + '">' + avatarMarkup(p.peer_id) + '<span><strong>' + esc(label) + '</strong>' + incompatMark(p) + dirtyMark(p) + hostileMark(p, p.peer_id, currentCommunity()) + '<small>' + esc(p.endpoint || '') + (p.relay ? ' · ' + esc(T.relay_badge) : '') + '</small>' + (description ? '<small class="profile-description">' + esc(description) + '</small>' : '') + '</span></button></div>';
  });
  if (offline.length) {
    h += '<h3>' + esc(T.known_peers) + '</h3>';
    offline.forEach(function (p) {
      var offLabel = authorName(p.peer_id, '', currentCommunity());
      var description = profileDescription(p.peer_id, currentCommunity());
      h += '<div class="person known">' + avatarMarkup(p.peer_id) + '<strong>' + esc(offLabel) + '</strong>' + incompatMark(p) + dirtyMark(p) + hostileMark(p, p.peer_id, currentCommunity()) + '<small>' + esc(p.endpoint || '') + '</small>' + (description ? '<small class="profile-description">' + esc(description) + '</small>' : '') + (p.incompatible ? '' : '<button type="button" class="action-button action-secondary" data-act="connect" data-peer="' + esc(p.peer_id) + '">' + esc(T.connect_peer) + '</button>') + '</div>';
    });
  }
  return h;
}
function wallLocked() {
  var cid = currentCommunity();
  if (!cid || !state || !state.wall_mod_only || !state.wall_mod_only[cid]) return false;
  var list = state.communities || [];
  for (var i = 0; i < list.length; i++) {
    if (list[i].id === cid) return !list[i].creator;
  }
  return true;
}
function wallBanned() {
  var cid = currentCommunity();
  return !!(cid && state && state.wall_banned && state.wall_banned[cid]);
}
function peersFor(cid) {
  if (!state || !state.peers) return [];
  return state.peers[cid] || [];
}
function paintChats() {
  var cid = currentCommunity();
  var none = !state || !state.communities || !state.communities.length;
  document.getElementById('pm-empty').hidden = !none;
  document.getElementById('room-empty').hidden = !none;
  document.getElementById('wall-empty').hidden = !none;
  document.getElementById('pm-empty').textContent = T.no_community;
  document.getElementById('room-empty').textContent = T.no_community;
  document.getElementById('wall-empty').textContent = T.no_community;
  document.getElementById('form-pm').hidden = none;
  document.getElementById('form-room').hidden = none;
  var banned = !none && wallBanned();
  var locked = !none && wallLocked();
  document.getElementById('form-wall').hidden = none || locked || banned;
  var wallComposerSection = document.getElementById('wall-composer-section');
  if (wallComposerSection) wallComposerSection.hidden = none || locked || banned;
  var composeHelp = document.getElementById('wall-compose-help');
  if (composeHelp) composeHelp.hidden = locked || banned;
  var lockEl = document.getElementById('wall-locked');
  if (lockEl) {
    lockEl.hidden = !locked;
    lockEl.textContent = banned ? (T.wall_banned || '') : (T.wall_locked || '');
  }
  if (!(state && state.ollama_expert)) botProfile = 'default';
  var people = peersFor(cid);
  document.getElementById('pm-people').innerHTML = peopleHTML(people, selectedPM, true);
  document.getElementById('room-people').innerHTML = peopleHTML(people, '', false);
  var allThread = (state && state.pm && state.pm[selectedPM]) || [];
  // A peer and the bot can have threads in several communities. Show only the
  // conversation owned by the community selected in the interface.
  var thread = allThread.filter(function (m) {
    return (m.community_id || '') === (cid || '');
  });
  var relay = people.some(function (p) { return p.peer_id === selectedPM && p.relay; });
  fillMessages(document.getElementById('pm-messages'), thread, selectedPM ? (relay ? T.relay_note + ' ' + T.empty_pm : T.empty_pm) : T.pick_peer);
  var room = ((state && state.chat && state.chat[cid]) || []).filter(function (m) { return !m.pm; });
  fillMessages(document.getElementById('room-messages'), room, T.empty_room);
  var wall = (state && state.wall && state.wall[cid]) || [];
  var wallModerator = isCreator();
  var loading = !!(cid && state && state.wall_loading && state.wall_loading[cid]);
  var loadEl = document.getElementById('wall-loading');
  if (loadEl) {
    loadEl.hidden = !loading;
    loadEl.textContent = T.wall_loading || '';
  }
  paintWallSync(cid);
  var olderBtn = document.getElementById('wall-older');
  if (olderBtn) olderBtn.hidden = !(cid && state && state.wall_older && state.wall_older[cid]);
  var box = document.getElementById('wall-messages');
	var sig = JSON.stringify(wall) + (loading ? ':1' : ':0') + (imageSrc(state && state.avatar) ? ':a' : '') + ':' + ((state && state.self) || '') + (wallModerator ? ':mod' : ':member') + ':' + ((state && state.profile_rev) || 0);
  if (box.dataset.sig !== sig) {
    var near = box.scrollTop < 80;
    var prev = box.scrollTop;
    var prevHeight = box.scrollHeight;
    box.dataset.sig = sig;
    if (!wall.length) {
      box.innerHTML = loading ? '' : '<p class="help">' + esc(T.empty_wall) + '</p>';
    } else {
      box.innerHTML = wall.slice().reverse().map(function (m) {
        var when = m.ts ? new Date(m.ts * 1000).toLocaleString() : '';
        var stamp = when ? '<time>' + esc(when) + '</time>' : '';
        var reportBtn = (state && m.from === state.self) ? '' : '<button type="button" class="action-button action-report" data-wall="report" data-ts="' + m.ts + '">' + esc(T.report) + '</button> ';
        var deleteBtn = (wallModerator || (state && m.from === state.self)) ? '<button type="button" class="action-button action-danger" data-wall="delete" data-ts="' + m.ts + '">' + esc(T.delete_msg) + '</button>' : '';
        return '<article class="post">' + avatarMarkup(m.from, m.name) + '<div class="post-body"><div class="who"><span>' + esc(authorName(m.from, m.name)) + '</span>' + hostileMark(null, m.from, cid, m.name_hostile) + stamp + '</div><div class="text rich">' + renderWallBody(m.text) + '</div>' + reactionBar(m) + '<div class="msg-actions action-row">' + reportBtn + deleteBtn + '</div></div></article>';
      }).join('');
    }
    box.scrollTop = near ? 0 : prev + box.scrollHeight - prevHeight;
  }
}
function reactionBar(m, target) {
  target = target || {scope: 'wall', id: m.ts, community: currentCommunity()};
  var scope = target.scope || 'wall';
  var idea = scope === 'idea';
  var id = target.id;
  var community = target.community || currentCommunity();
  var reacts = m.reactions || {};
  var names = Object.keys(emojiByName).filter(function (name) { return reacts[name] && reacts[name].length; });
  var html = '<div class="reacts">';
  names.forEach(function (name) {
    var peers = reacts[name];
    var mine = state && peers.indexOf(state.self) >= 0;
    if (idea && target.archived) {
      html += '<span class="meta">' + emojiByName[name] + ' ' + peers.length + '</span> ';
    } else {
      html += '<button type="button" class="ghost react' + (mine ? ' mine' : '') + '" data-reaction="react" data-reaction-scope="' + esc(scope) + '" data-reaction-id="' + esc(id) + '" data-reaction-community="' + esc(community) + '" data-reaction-name="' + esc(name) + '">' + emojiByName[name] + ' ' + peers.length + '</button>';
    }
  });
  if (!idea || !target.archived) {
    html += '<button type="button" class="ghost react-add" data-reaction="add" data-reaction-scope="' + esc(scope) + '" data-reaction-id="' + esc(id) + '" data-reaction-community="' + esc(community) + '" data-tip="' + esc(T.react_help || '') + '" aria-label="' + esc(T.react_help || '') + '">☺</button>';
  }
  return html + '</div>';
}
function hasPathSeparator(name) {
  // The backend accepts only a base name, so both separators are unsafe on
  // every platform even when the browser runs on just one of them.
  name = String(name || '');
  return name.indexOf('/') >= 0 || name.indexOf('\\') >= 0;
}
function transferItem(d, incoming) {
  var pct = d.total ? Math.min(100, Math.round(100 * d.offset / d.total)) : 0;
  var who = (incoming ? T.from_peer : T.to_peer) + ' ' + short(d.peer_id);
  if (incoming && d.sources > 1) {
    who = T.from_peer + ' ' + d.sources + ' ' + (d.sources === 1 ? T.search_source : T.search_sources);
  }
  var canOpenDownload = incoming && d.status === 'done' && !hasPathSeparator(d.name);
  var name = canOpenDownload
    ? '<button type="button" class="action-button action-secondary" data-open-download="' + esc(d.name) + '" title="' + esc(T.open_download_folder || '') + '">' + esc(d.name) + '</button>'
    : '<strong>' + esc(d.name) + '</strong>';
  var controls = '';
  if (incoming && d.peer_id && d.name) {
    var btn = function (action, label) {
      return ' <button type="button" class="action-button ' + (action === 'delete' ? 'action-danger' : 'action-secondary') + '" data-transfer="' + action + '" data-peer="' + esc(d.peer_id) + '" data-name="' + esc(d.name) + '" data-hash="' + esc(d.hash || '') + '">' + esc(label) + '</button>';
    };
    if (d.status === 'active' || d.status === 'queued') controls += btn('pause', T.transfer_pause || '');
    if (d.status === 'paused') controls += btn('resume', T.transfer_resume || '');
    if (d.status === 'active' || d.status === 'queued' || d.status === 'paused' || d.status === 'error' || d.status === 'interrupted') {
      controls += btn('delete', T.transfer_delete || '');
    }
  }
  var rate = d.speed > 0 ? ' · ' + fmtBytes(d.speed) + '/s' : '';
  return '<li>' + name + ' · ' + esc(who) +
    '<div class="bar"><span style="width:' + pct + '%"></span></div>' +
    '<span class="meta">' + pct + '% · ' + fmtBytes(d.offset) + ' / ' + fmtBytes(d.total) + rate + ' · ' + esc(statusLabel(d.status)) + '</span>' + controls + '</li>';
}
function paintTransfers() {
  var downs = (state && state.downloads) || [];
  var ups = (state && state.uploads) || [];
  document.getElementById('down-list').innerHTML = downs.length ? downs.map(function (d) { return transferItem(d, true); }).join('') : '<li class="help">' + esc(T.no_incoming) + '</li>';
  document.getElementById('up-list').innerHTML = ups.length ? ups.map(function (d) { return transferItem(d, false); }).join('') : '<li class="help">' + esc(T.no_outgoing) + '</li>';
  paintSearch();
}
function peerCanSend() {
  var out = Object.create(null);
  var lists = (state && state.peers) || {};
  Object.keys(lists).forEach(function (cid) {
    (lists[cid] || []).forEach(function (p) {
      if (!p.peer_id || p.relay || !p.connected) return;
      if (!out[cid]) out[cid] = Object.create(null);
      out[cid][p.peer_id] = true;
    });
  });
  return out;
}
function peerCanQueue() {
  // The backend can wait for an admitted peer that is not connected yet, but
  // it cannot queue for a peer outside the current community member list.
  var out = Object.create(null);
  var lists = (state && state.peers) || {};
  Object.keys(lists).forEach(function (cid) {
    (lists[cid] || []).forEach(function (p) {
      if (!p.peer_id || p.relay) return;
      if (!out[cid]) out[cid] = Object.create(null);
      out[cid][p.peer_id] = true;
    });
  });
  return out;
}
function searchDropdown(id, title, open, rows) {
  return '<details class="dropdown" id="' + id + '"' + (open ? ' open' : '') + '><summary>' + esc(title) + '</summary><div class="dropdown-body"><ul class="plain">' + rows + '</ul></div></details>';
}
// paintFiles hides search and new shares when the administrator turned files off.
// An existing share can still be removed.
function paintFiles() {
  var off = !!(state && state.files_allowed === false);
  var form = document.getElementById('form-search');
  var note = document.getElementById('files-disabled');
  var shareNote = document.getElementById('files-disabled-share');
  var share = document.getElementById('browse-share');
  var dlShare = document.getElementById('dl-share');
  var results = document.getElementById('search-results');
  if (form) form.hidden = off;
  if (note) note.hidden = !off;
  if (shareNote) shareNote.hidden = !off;
  if (share) share.disabled = off;
  if (dlShare) dlShare.disabled = off;
  if (results) results.hidden = off;
}
function paintSearch() {
  if (state && state.files_allowed === false) return;
  var hits = (state && state.search) || [];
  var box = document.getElementById('search-results');
  var key = (state && state.search_status) || '';
  var sig = JSON.stringify(hits) + '|' + key + '|' + JSON.stringify(peerCanSend()) + '|' + JSON.stringify(peerCanQueue());
  if (box.dataset.sig === sig) return;
  var wasLocal = document.getElementById('search-local-drop');
  var wasPeer = document.getElementById('search-peer-drop');
  var wasRecent = document.getElementById('search-recent-drop');
  var localOpen = !!(wasLocal && wasLocal.open);
  var peerOpen = !!(wasPeer && wasPeer.open);
  var recentOpen = !!(wasRecent && wasRecent.open);
  var online = peerCanSend();
  var queueable = peerCanQueue();
  var status = document.getElementById('search-status');
  var local = hits.filter(function (h) { return h.local; });
  var recent = hits.filter(function (h) { return h.seen && !h.local; });
  var remote = hits.filter(function (h) { return !h.local && !h.seen; });
  var localRows = local.map(function (h) {
    var open = h.path ? ' <button type="button" class="action-button action-secondary" data-open="' + esc(h.path) + '">' + esc(T.open_location) + '</button>' : '';
    return '<li>' + esc(h.name) + ' <span class="meta">(' + fmtBytes(h.size) + ')</span>' + open + '</li>';
  }).join('');
  var groups = Object.create(null);
  remote.forEach(function (h) {
    var key = JSON.stringify([h.community_id || '', h.hash || h.name, h.hash ? '' : h.size]);
    var group = groups[key];
    if (!group) group = groups[key] = {hit: h, peers: []};
    if (h.peer_id && group.peers.indexOf(h.peer_id) < 0) group.peers.push(h.peer_id);
  });
  var peerRows = Object.keys(groups).map(function (key) {
    var group = groups[key];
    var h = group.hit;
    var count = group.peers.length;
    var sourceLabel = count === 1 ? T.search_source : T.search_sources;
    // A multi-source request is accepted only when every submitted source has
    // a direct session in this community. Do not put stale or relay-only
    // offers in the request just because they appear in the search result.
    var live = group.peers.filter(function (id) { return online[h.community_id] && online[h.community_id][id]; });
    var button = live.length ? ' <button type="button" class="action-button action-secondary" data-dl-peers="' + esc(JSON.stringify(live)) + '" data-community="' + esc(h.community_id || '') + '" data-name="' + esc(h.name) + '" data-hash="' + esc(h.hash || '') + '" data-size="' + Number(h.size || 0) + '">' + esc(T.download) + '</button>' : '';
    return '<li>' + esc(h.name) + ' <span class="meta">(' + fmtBytes(h.size) + ' · ' + count + ' ' + esc(sourceLabel) + ')</span>' + button + '</li>';
  }).join('');
  var recentGroups = Object.create(null);
  recent.forEach(function (h) {
    var key = JSON.stringify([h.community_id || '', h.hash || h.name, h.hash ? '' : h.size]);
    var group = recentGroups[key];
    if (!group) group = recentGroups[key] = {hit: h, peers: []};
    if (h.peer_id && group.peers.indexOf(h.peer_id) < 0) group.peers.push(h.peer_id);
  });
  var recentRows = Object.keys(recentGroups).map(function (key) {
    var group = recentGroups[key];
    var h = group.hit;
    var count = group.peers.length;
    var who = count === 1 ? T.search_seen_member : T.search_seen_members;
    var live = group.peers.filter(function (id) { return online[h.community_id] && online[h.community_id][id]; });
    var button = live.length ? ' <button type="button" class="action-button action-secondary" data-dl-peers="' + esc(JSON.stringify(live)) + '" data-community="' + esc(h.community_id || '') + '" data-name="' + esc(h.name) + '" data-hash="' + esc(h.hash || '') + '" data-size="' + Number(h.size || 0) + '">' + esc(T.download) + '</button>' : '';
    // One peer is enough for the queue. Use a connected member for an
    // immediate start, or an admitted member that can wait for reconnecting.
    // A stale result naming an absent or relay-only peer gets no queue button.
    var eligible = queueable[h.community_id] || {};
    var waitingPeer = '';
    for (var i = 0; i < group.peers.length; i++) {
      if (eligible[group.peers[i]]) { waitingPeer = group.peers[i]; break; }
    }
    var queuePeer = live.length ? live[0] : waitingPeer;
    var queue = queuePeer ? ' <button type="button" class="action-button action-secondary" data-dl-queue="' + esc(queuePeer) + '" data-community="' + esc(h.community_id || '') + '" data-name="' + esc(h.name) + '" data-hash="' + esc(h.hash || '') + '" data-size="' + Number(h.size || 0) + '">' + esc(T.queue_download || '') + '</button>' : '';
    return '<li>' + esc(h.name) + ' <span class="meta">(' + fmtBytes(h.size) + ' · ' + count + ' ' + esc(who) + ')</span>' + button + queue + '</li>';
  }).join('');
  if (recentRows) {
    recentRows = '<li><button type="button" class="action-button action-secondary" data-queue-recent="1">' + esc(T.queue_download_all || '') + '</button></li>' + recentRows;
  }
  document.getElementById('search-local').innerHTML = local.length ? searchDropdown('search-local-drop', T.search_local_heading + ' (' + local.length + ')', localOpen, localRows) : '';
  document.getElementById('search-peers').innerHTML = remote.length ? searchDropdown('search-peer-drop', T.search_peer_heading + ' (' + remote.length + ')', peerOpen, peerRows) : '';
  document.getElementById('search-recent').innerHTML = recent.length ? searchDropdown('search-recent-drop', T.search_recent_heading + ' (' + recent.length + ')', recentOpen, recentRows) : '';
  var msg = (!hits.length && key && key !== 'ok' && T['search_' + key]) || '';
  status.hidden = !msg;
  status.textContent = msg;
  box.dataset.sig = sig;
}
let templateList = [];
let templatesFor = null;
let templatesLoading = false;
let templatesReload = false;
let templateReplace = {};
let templateHistory = {};
let templateReported = {};
let templateThemeReports = [];
// templateWhen formats one upload time in the language of this page.
function templateWhen(ts) {
  var n = Number(ts);
  if (!isFinite(n) || n <= 0) return '';
  var d = new Date(n * 1000);
  if (isNaN(d.getTime())) return '';
  var lang = (state && state.language) === 'en_US' ? 'en-US' : 'fr-FR';
  try {
    return d.toLocaleString(lang, { year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit' });
  } catch (e) {
    return '';
  }
}
// templateHistoryLine renders one upload as "id date add" or "id date update".
function templateHistoryLine(row) {
  if (!row || typeof row !== 'object') return '';
  var id = String(row.id || '');
  var when = templateWhen(row.at);
  var op = row.op === 'update' ? 'update' : (row.op === 'add' ? 'add' : '');
  if (!id || !when || !op) return '';
  return id + ' ' + when + ' ' + op;
}
// builtinTheme reports a shipped appearance. Those ids stay with the client.
function builtinTheme(id) {
  return id === 'light' || id === 'dark' || id === 'waste';
}
// refreshTemplateHistory fills the tooltip beside the theme list.
// The word is shown for an uploaded theme. Shipped appearances are included
// with the client, so the control stays hidden. At most 25 lines, newest first.
function refreshTemplateHistory() {
  var el = document.getElementById('template-history');
  if (!el) return;
  var sel = document.getElementById('template-id');
  var id = sel ? sel.value : '';
  el.hidden = builtinTheme(id) || !id;
  if (el.hidden) {
    el.dataset.tip = '';
    if (tipAnchor === el) hideTipNow();
    return;
  }
  var current = null;
  (templateList || []).forEach(function (t) {
    if (t.id === id) current = t;
  });
  var name = current ? (current.name || '') : '';
  var rows = (templateHistory && templateHistory[name]) || [];
  var lines = [];
  for (var i = 0; i < rows.length && lines.length < 25; i++) {
    var line = templateHistoryLine(rows[i]);
    if (line) lines.push(line);
  }
  if (!lines.length && current && current.created_at) {
    var fallback = templateHistoryLine({id: current.id, at: current.created_at, op: 'add'});
    if (fallback) lines.push(fallback);
  }
  el.dataset.tip = lines.length ? lines.join('\n') : (T.template_history_empty || '');
  if (tipAnchor === el && tipEl && !tipEl.hidden) placeTip(el);
}
// refreshTemplateReports shows Signaler on an uploaded theme, and Supprimer
// only for a theme moderator when that theme has already been reported.
// Shipped appearances stay. The server repeats both checks.
function refreshTemplateReports() {
  var report = document.getElementById('template-report');
  var remove = document.getElementById('template-remove');
  var sel = document.getElementById('template-id');
  var id = sel ? sel.value : '';
  var uploaded = !!id && !builtinTheme(id);
  if (report) report.hidden = !uploaded;
  if (remove) remove.hidden = !(uploaded && state && state.theme_moderator && !!templateReported[id]);
}
function templateFault(text) {
  var msg = String(text || '').trim();
  if (msg === 'not reported') return T.template_not_reported || msg;
  if (msg === 'not moderator') return T.template_not_moderator || msg;
  return msg;
}
function reportTemplate(id) {
  if (!id || builtinTheme(id)) return;
  postJSON('/template-report', {id: id}).then(function () {
    notice(T.template_reported || '', 'ok');
    loadTemplates(true);
  }).catch(function (e) { notice(templateFault(e.message)); });
}
function removeTemplate(id) {
  if (!id || builtinTheme(id)) return;
  if (!window.confirm(T.template_remove_confirm || '')) return;
  postJSON('/template-remove', {id: id}).then(function () {
    notice(T.template_removed || '', 'ok');
    if (state && state.template_id === id) location.reload();
    else loadTemplates(true);
  }).catch(function (e) { notice(templateFault(e.message)); });
}
function ignoreTemplate(id) {
  if (!id || builtinTheme(id)) return;
  postJSON('/template-ignore', {id: id}).then(function () {
    notice(T.report_ignored || '', 'ok');
    loadTemplates(true);
  }).catch(function (e) { notice(templateFault(e.message)); });
}
function paintTemplateSelect() {
  var sel = document.getElementById('template-id');
  if (!sel || sel.dataset.hold === '1' || document.activeElement === sel) return;
  var items = (templateList || []).map(function (t) { return {value: t.id, label: t.name || t.id}; });
  if (!items.length) items = [{value: 'light', label: 'Light'}, {value: 'dark', label: 'Dark'}, {value: 'waste', label: 'Waste'}];
  syncSelect(sel, items, false);
  var want = (state && state.template_id) || 'light';
  if (templateReplace[want]) want = templateReplace[want];
  var values = Array.prototype.map.call(sel.options, function (o) { return o.value; });
  if (values.indexOf(want) >= 0) sel.value = want;
  refreshTemplateHistory();
  refreshTemplateReports();
}
async function loadTemplates(force) {
  var url = (state && state.server_url) || '';
  var mark = url + '|' + (state && state.moderator ? '1' : '0') + '|' + (state && state.theme_moderator ? '1' : '0');
  if (!force && templatesFor === mark) return;
  // The two-second refresh must not start another list read while the first
  // one is still waiting on the server. Each read also asks for theme reports.
  if (templatesLoading) {
    if (force) templatesReload = true;
    return;
  }
  templatesLoading = true;
  try {
    var r = await fetch('/templates');
    if (!r.ok) return;
    var d = await r.json();
    templatesFor = mark;
    templateList = d.templates || [];
    templateReplace = d.replaced || {};
    templateHistory = d.history || {};
    templateReported = {};
    (d.reported || []).forEach(function (id) { templateReported[id] = true; });
    templateThemeReports = d.theme_reports || [];
    if (state && templateReplace[state.template_id]) state.template_id = templateReplace[state.template_id];
    var note = document.getElementById('template-status');
    if (note) note.textContent = d.from_server ? '' : (T.templates_offline || '');
    paintTemplateSelect();
    paintReports();
  } catch (e) {}
  finally {
    templatesLoading = false;
    if (templatesReload) {
      templatesReload = false;
      loadTemplates(true);
    }
  }
}
function hookLine(c) {
  if (!c.creator) return '';
  if (state && state.hooks_allowed === false) {
    return '<span class="hook"><span class="meta">' + esc(T.hook_disabled || '') + '</span></span>';
  }
  var h = (state.hooks && state.hooks[c.id]) || {};
  var bits = '<span class="hook"><button type="button" class="info" data-tip="' + esc(T.hook_help || '') + '">i</button> ';
  if (h.url) {
    bits += '<code class="hook-url">' + esc(h.url) + '</code> ';
    bits += '<button type="button" class="action-button action-secondary" data-hook="rotate" data-id="' + esc(c.id) + '">' + esc(T.hook_rotate) + '</button> ';
    bits += '<button type="button" class="action-button action-secondary" data-hook="off" data-id="' + esc(c.id) + '">' + esc(T.hook_off) + '</button>';
  } else if (h.enabled) {
    bits += '<span class="meta">' + esc(T.hook_missing) + '</span> ';
    bits += '<button type="button" class="action-button action-secondary" data-hook="rotate" data-id="' + esc(c.id) + '">' + esc(T.hook_rotate) + '</button>';
  } else {
    bits += '<button type="button" class="action-button action-secondary" data-hook="on" data-id="' + esc(c.id) + '">' + esc(T.hook_on) + '</button>';
  }
  return bits + '</span>';
}
function wallLine(c) {
  if (!c.creator) return '';
  var on = !!(state.wall_mod_only && state.wall_mod_only[c.id]);
  var h = '<span class="hook"><button type="button" class="info" data-tip="' + esc(T.wall_mod_only_help || '') + '">i</button> <label><input type="checkbox" data-wall-lock="' + esc(c.id) + '"' + (on ? ' checked' : '') + '> ' + esc(T.wall_mod_only || '') + '</label>';
  var peers = (state.wall_banned_peers && state.wall_banned_peers[c.id]) || [];
  peers.forEach(function (peer) { h += '<br><small>' + esc(T.wall_banned_member || '') + ' ' + esc(short(peer)) + '</small> <button type="button" class="action-button action-secondary" data-wall-restore="' + esc(c.id) + '" data-peer="' + esc(peer) + '">' + esc(T.wall_restore || '') + '</button>'; });
  return h + '</span>';
}
function wordFilterLine(c) {
  if (!c.creator) return '';
  var on = !!(state.word_filter && state.word_filter[c.id]);
  return '<span class="hook"><button type="button" class="info" data-tip="' + esc(T.word_filter_help || '') + '">i</button> <label><input type="checkbox" data-word-filter="' + esc(c.id) + '"' + (on ? ' checked' : '') + '> ' + esc(T.word_filter || '') + '</label></span>';
}
// paintNumber copies a settings value into a number field.
// A field the user is editing, or one waiting for its save to come back,
// is left alone: the two-second refresh would otherwise put the old value back.
function paintNumber(el, value, force) {
  if (!el) return;
  var shown = String(value);
  if (!force) {
    if (el.dataset.hold === '1' && el.value !== shown) return;
    if (document.activeElement === el && el.value !== shown) return;
  }
  el.value = shown;
  if (el.value === shown) el.dataset.hold = '';
}
function paintSettings() {
  if (!state) return;
  var url = document.getElementById('server-url');
  if (document.activeElement !== url) url.value = state.server_url || '';
  document.getElementById('listen-addr').textContent = state.listen || '';
  var lang = document.getElementById('lang');
  if (lang && lang.dataset.hold !== '1' && document.activeElement !== lang && state.language) lang.value = state.language;
  paintTemplateSelect();
  loadTemplates(false);
  var persistChatOutbox = document.getElementById('persist-chat-outbox');
  if (persistChatOutbox && persistChatOutbox.dataset.hold !== '1' && document.activeElement !== persistChatOutbox) persistChatOutbox.checked = !!state.persist_chat_outbox;
  var nick = document.getElementById('nick');
  if (nick && document.activeElement !== nick) nick.value = state.nickname || '';
  var description = document.getElementById('description');
  if (description && document.activeElement !== description && description.dataset.hold !== '1') description.value = state.description || '';
  var updateSource = document.getElementById('update-source');
  if (updateSource) {
    if (state.update_source === 'custom') updateSource.textContent = T.update_source_custom || '';
    else if (state.update_source === 'forge') updateSource.textContent = T.update_source_forge || '';
    else updateSource.textContent = T.update_inactive || '';
  }
  var updateChannel = document.getElementById('update-channel');
  var updateChannelSelect = document.getElementById('update-channel-select');
  var channelKey = 'update_channel_' + (state.update_channel || '');
  var channelText = T[channelKey] || state.update_channel || '';
  if (updateChannel) {
    updateChannel.hidden = !state.update_channel_locked;
    updateChannel.textContent = state.update_channel_locked ? channelText : '';
  }
  if (updateChannelSelect) {
    updateChannelSelect.hidden = !!state.update_channel_locked || !state.update_ready;
    var devOpt = updateChannelSelect.querySelector('option[value="dev"]');
    if (devOpt) devOpt.hidden = state.update_source === 'custom';
    if (state.update_source === 'custom' && updateChannelSelect.value === 'dev') updateChannelSelect.value = 'stable';
    if (updateChannelSelect.dataset.hold !== '1' && document.activeElement !== updateChannelSelect && state.update_channel) {
      updateChannelSelect.value = state.update_channel;
    }
  }
  var updateURL = document.getElementById('update-url');
  if (updateURL) updateURL.textContent = state.update_url || (T.update_url_none || '');
  var updateStale = document.getElementById('update-stale');
  if (updateStale) {
    updateStale.hidden = !state.update_stale;
    updateStale.textContent = state.update_stale ? (T.update_stale || '') : '';
  }
  var updateHTTP = document.getElementById('update-http');
  if (updateHTTP) {
    updateHTTP.hidden = !state.update_http_warn;
    updateHTTP.textContent = state.update_http_warn ? (T.update_http_warn || '') : '';
  }
  var gitAuto = document.getElementById('git-auto');
  if (gitAuto && document.activeElement !== gitAuto) {
    gitAuto.checked = !!state.git_auto_check;
    gitAuto.disabled = !!state.update_check_locked;
  }
  var gitInstall = document.getElementById('git-auto-install');
  if (gitInstall && document.activeElement !== gitInstall) {
    gitInstall.checked = !!state.git_auto_install && !!state.git_auto_check;
    gitInstall.disabled = !state.git_auto_check || !!state.update_install_locked;
  }
  var gitNote = document.getElementById('git-status');
  if (gitNote) {
    var note = state.git_check || '';
    gitNote.textContent = note ? ((T.update_status_label || '') + note) : '';
  }
  var dlCurrent = document.getElementById('dl-current');
  if (dlCurrent) dlCurrent.textContent = state.download_dir || '';
  var dlShare = document.getElementById('dl-share');
  if (dlShare && dlShare.dataset.hold !== '1' && document.activeElement !== dlShare) dlShare.checked = !!state.share_downloads;
  paintNumber(document.getElementById('max-downloads'), state.max_downloads || 4);
  paintNumber(document.getElementById('max-uploads'), state.max_uploads || 2);
  paintNumber(document.getElementById('upload-mbps'), state.upload_mbps || 0);
  if (!dlBrowseReady && state.download_dir) { dlBrowseReady = true; loadDlBrowse(state.download_dir); }
  var preview = document.getElementById('avatar-preview');
  var avatarSrc = imageSrc(state.avatar);
  if (preview) {
    preview.hidden = !avatarSrc;
    if (avatarSrc) preview.src = avatarSrc;
  }
  paintAvatarPicks();
  var items = (state.communities || []).map(function (c) { return {value: c.id, label: c.name}; });
  syncSelect(document.getElementById('ctx-community'), items, false);
  syncSelect(document.getElementById('share-community'), items, true);
  document.getElementById('community-list').innerHTML = (state.communities || []).map(function (c) {
    return '<li><strong>' + esc(c.name) + '</strong> <span class="meta">' + esc(short(c.id)) + '</span> <a class="ghost" data-invite="' + esc(c.id) + '" href="/invite-file?id=' + encodeURIComponent(c.id) + '" download="' + esc(c.name) + '.f2finvite">' + esc(T.invite) + '</a> <button type="button" class="action-button action-secondary" data-leave="' + esc(c.id) + '" data-name="' + esc(c.name) + '" data-creator="' + (c.creator ? '1' : '0') + '">' + esc(T.leave) + '</button>' + wallLine(c) + wordFilterLine(c) + hookLine(c) + '</li>';
  }).join('') || '<li class="help">' + esc(T.no_community) + '</li>';
  paintModPolicy();
  document.getElementById('shared-list').innerHTML = (state.shared_dirs || []).map(function (d) {
    var scope = d.community ? d.community : T.all_communities;
    return '<li><code>' + esc(d.path) + '</code> <span class="meta">— ' + esc(scope) + '</span> <button type="button" class="action-button action-secondary" data-unshare="' + esc(d.path) + '" data-unshare-community="' + esc(d.community || '') + '">' + esc(T.unshare) + '</button></li>';
  }).join('');
}
function paintModPolicy() {
  var form = document.getElementById('form-mod-policy');
  var none = document.getElementById('mod-policy-none');
  if (!form || !none) return;
  var list = (state.communities || []).filter(function (c) { return c.creator; });
  if (!list.length) {
    none.hidden = false;
    form.hidden = true;
    return;
  }
  none.hidden = true;
  form.hidden = false;
  var ready = !!(state && state.ollama);
  var off = document.getElementById('mod-policy-off');
  if (off) off.hidden = ready;
  form.querySelectorAll('select, textarea, button').forEach(function (el) { el.disabled = !ready; });
  var sel = document.getElementById('mod-community');
  if (sel && document.activeElement !== sel) {
    var cur = sel.value;
    sel.innerHTML = list.map(function (c) {
      return '<option value="' + esc(c.id) + '">' + esc(c.name) + '</option>';
    }).join('');
    if (cur && list.some(function (c) { return c.id === cur; })) sel.value = cur;
  }
  fillModPolicy();
}
function fillModPolicy() {
  var sel = document.getElementById('mod-community');
  var level = document.getElementById('mod-level');
  var prompt = document.getElementById('mod-prompt');
  if (!sel || !level || !prompt || !state.mod_policies || !state.mod_policies[sel.value]) return;
  var p = state.mod_policies[sel.value];
  if (document.activeElement !== level) level.value = p.level || 'off';
  if (document.activeElement !== prompt) prompt.value = p.prompt || '';
}
function formatDuration(sec) {
  sec = Math.max(0, sec | 0);
  var h = Math.floor(sec / 3600);
  var m = Math.floor((sec % 3600) / 60);
  var s = sec % 60;
  if (h) return h + ' h ' + m + ' min';
  if (m) return m + ' min ' + s + ' s';
  return s + ' s';
}
function paintIndex() {
  var el = document.getElementById('index-status');
  var textEl = document.getElementById('index-status-text');
  var btn = document.getElementById('index-pause');
  var reindexBtn = document.getElementById('reindex-all');
  if (!el || !textEl || !btn) return;
  var paused = !!(state && state.index_paused);
  var running = !!(state && state.indexing);
  if (reindexBtn) reindexBtn.disabled = paused || running || !!(state && state.index_full_pending) || !!(state && state.files_allowed === false);
  if (!paused && !running) {
    el.hidden = true;
    return;
  }
  var text = T.indexing_paused || '';
  btn.textContent = T.index_resume || '';
  btn.dataset.pause = '0';
  if (!paused) {
    var sec = Math.floor(Date.now() / 1000 - (state.indexing_since || 0));
    text = (T.indexing || '') + ' — ' + (T.indexing_elapsed || '') + ' ' + formatDuration(sec);
    if (state.indexing_files > 0) text += ' — ' + state.indexing_files + ' ' + (T.indexing_files || '');
    btn.textContent = T.index_pause || '';
    btn.dataset.pause = '1';
  }
  if (textEl.textContent !== text) textEl.textContent = text;
  textEl.dataset.tip = text;
  el.hidden = false;
}
function fillSearchKinds() {
  var sel = document.getElementById('search-kind');
  if (!sel || sel.dataset.ready) return;
  var opts = [
    ['', T.search_kind_all],
    ['image', T.search_kind_image],
    ['audio', T.search_kind_audio],
    ['video', T.search_kind_video],
    ['doc', T.search_kind_doc],
    ['archive', T.search_kind_archive]
  ];
  sel.innerHTML = opts.map(function (o) {
    return '<option value="' + esc(o[0]) + '">' + esc(o[1] || '') + '</option>';
  }).join('');
  sel.dataset.ready = '1';
}
function paintIndexMemory() {
  var el = document.getElementById('index-memory');
  if (!el) return;
  var level = state && state.index_memory;
  var show = state && state.server_ok && state.moderator && (level === 'high' || level === 'full');
  if (!show) {
    el.hidden = true;
    return;
  }
  var raw = level === 'full' ? T.index_memory_full : T.index_memory_high;
  var text = String(raw || '').replace('{pct}', String(state.index_memory_percent || 0));
  el.className = level === 'full' ? 'banner bad' : 'banner wait';
  el.hidden = false;
  if (el.textContent !== text) el.textContent = text;
}
// exposureRows normalizes the moderator warnings. An older reply may still
// send a bare code; that warning stays visible at moderate severity.
function exposureRows() {
  var raw = (state && state.exposure) || [];
  var rows = [];
  for (var i = 0; i < raw.length; i++) {
    var item = raw[i];
    var code = '';
    var severity = 'moderate';
    var port = 0;
    if (typeof item === 'string') {
      code = item;
    } else if (item && item.code) {
      code = String(item.code);
      if (item.severity === 'high' || item.severity === 'low' || item.severity === 'moderate') severity = item.severity;
      port = Number(item.port) || 0;
    }
    if (!code || !T['exposure_' + code]) continue;
    rows.push({ code: code, severity: severity, port: port });
  }
  return rows;
}
// paintAttention adds the reusable .attention class while items remain
// to consult. .attention-seen keeps the fill and stops the pulse, for
// example once the matching window is open. An empty list removes both.
function paintAttention(button, pending, seen) {
  if (!button) return;
  button.classList.toggle('attention', !!pending);
  button.classList.toggle('attention-seen', !!pending && !!seen);
}
// paintExposure shows the moderator button only when the server sent warnings.
// The window groups those warnings by severity. A closed LAN setting stays listed.
function paintExposure() {
  var open = document.getElementById('exposure-open');
  var box = document.getElementById('exposure-box');
  var list = document.getElementById('exposure-list');
  if (!open || !box || !list) return;
  var rows = exposureRows();
  var show = !!(state && state.server_ok && state.moderator && rows.length);
  open.hidden = !show;
  if (!show) exposureOpen = false;
  paintAttention(open, show, exposureOpen);
  box.hidden = !exposureOpen;
  if (!exposureOpen) return;
  var groups = [
    ['high', T.exposure_high || ''],
    ['moderate', T.exposure_moderate || ''],
    ['low', T.exposure_low || '']
  ];
  var fallbackPort = String((state && state.exposure_port) || 8080);
  var html = '';
  for (var g = 0; g < groups.length; g++) {
    var items = '';
    for (var i = 0; i < rows.length; i++) {
      if (rows[i].severity !== groups[g][0]) continue;
      var text = String(T['exposure_' + rows[i].code] || '');
      var port = rows[i].port > 0 ? String(rows[i].port) : fallbackPort;
      items += '<li class="' + groups[g][0] + '">' + esc(text.replace('{port}', port)) + '</li>';
    }
    if (!items) continue;
    html += '<h3>' + esc(groups[g][1]) + '</h3><ul>' + items + '</ul>';
  }
  if (list.innerHTML !== html) list.innerHTML = html;
}
function paintTerms() {
  var open = document.getElementById('terms-open');
  var box = document.getElementById('terms-box');
  var body = document.getElementById('terms-text');
  var accept = document.getElementById('terms-accept');
  var close = document.getElementById('terms-close');
  if (!open || !box || !body || !accept || !close) return;
  var text = (state && state.terms_text) || '';
  var pending = !!(state && state.terms_pending && text);
  open.hidden = !text;
  if (pending) termsRead = false;
  var show = pending || (termsRead && !!text);
  box.hidden = !show;
  accept.hidden = !pending;
  close.hidden = pending || !show;
  if (show && body.textContent !== text) body.textContent = text;
}
// reportsPageSize is how many reports one section shows before the rest
// stay behind the older-reports button. Each row starts folded.
var reportsPageSize = 8;
var reportsShown = { wall: reportsPageSize, theme: reportsPageSize, poll: reportsPageSize, idea: reportsPageSize };
var reportsUnfolded = {};
var templateSwatch = {};
// resetReportWindow folds the list back to the first page.
// Closing the dialog calls it, so the next open does not paint every report.
function resetReportWindow() {
  reportsShown = { wall: reportsPageSize, theme: reportsPageSize, poll: reportsPageSize, idea: reportsPageSize };
  reportsUnfolded = {};
}
// reportWho is the nickname and the short id of one person.
// A missing nickname leaves the short id alone. stored is the name kept with the post.
// community is explicit for reports so a peer's profile cannot cross communities.
function reportWho(peer, stored, community) {
  if (isBotPeer(peer)) return T.bot || 'Bot';
  var id = short(peer);
  var name = authorName(peer, stored, community);
  if (name && name !== id) return name + ' (' + id + ')';
  return id;
}
// peerIDLike is true when the value can be a member id.
function peerIDLike(id) {
  return /^[0-9a-fA-F]{8,128}$/.test(String(id || ''));
}
// posterLabel is the author of a reported wall post.
// A peer id becomes a nickname and a short id. Any other stored label is shown as text.
function posterLabel(author, stored, community) {
  author = String(author || '').trim();
  if (!author) return '';
  if (peerIDLike(author)) return reportWho(author, stored, community);
  return author;
}
// uploaderLabel is the user who uploaded a reported theme.
// Only a peer id is accepted. A free-text author label stays blank.
function uploaderLabel(peer, community) {
  peer = String(peer || '').trim();
  if (!peerIDLike(peer)) return '';
  return reportWho(peer, '', community);
}
// reportSentence is the visible line: kind, person, reporter, and receipt date.
// A post names its author. A theme names the user who uploaded it.
// An unknown person uses its own sentence so the French stays grammatical.
function reportSentence(kind, peer, person, stored, when, community) {
  var whenText = when || '—';
  if (kind === 'skin') {
    var uploaded = uploaderLabel(person, community);
    var skinKey = uploaded ? 'reports_line_skin' : 'reports_line_skin_unknown';
    return String(T[skinKey] || '').replace('{uploader}', uploaded).replace('{who}', reportWho(peer, '', community)).replace('{when}', whenText);
  }
  var known = !!posterLabel(person, stored, community);
  var key = known ? 'reports_line_post' : 'reports_line_post_unknown';
  return String(T[key] || '').replace('{author}', posterLabel(person, stored, community)).replace('{who}', reportWho(peer, '', community)).replace('{when}', whenText);
}
// posterChip is the person shown above the reported element.
// kind is post or skin, so a theme uses the uploading user.
function posterChip(kind, person, stored, community) {
  if (kind === 'skin') {
    if (!uploaderLabel(person, community)) return '<p class="poster unknown">' + esc(T.reports_uploader_unknown || '') + '</p>';
    return '<div class="poster">' + avatarMarkup(String(person).trim(), '', community) + '<span>' + esc(uploaderLabel(person, community)) + '</span></div>';
  }
  if (!posterLabel(person, stored, community)) return '<p class="poster unknown">' + esc(T.reports_author_unknown || '') + '</p>';
  person = String(person || '').trim();
  if (peerIDLike(person)) {
    return '<div class="poster">' + avatarMarkup(person, stored, community) + '<span>' + esc(posterLabel(person, stored, community)) + '</span></div>';
  }
  return '<p class="poster">' + esc(posterLabel(person, stored, community)) + '</p>';
}
// themeUploader is the peer who signed the upload.
// The report line is preferred. The theme list fills a blank. A label is ignored.
function themeUploader(id, row) {
  var raw = row && row.uploader;
  if (peerIDLike(raw)) return String(raw);
  var found = '';
  (templateList || []).forEach(function (t) {
    if (!found && t && t.id === id && peerIDLike(t.uploader)) found = String(t.uploader);
  });
  return found;
}
// safePreviewColor accepts only a color that can sit in a style attribute.
function safePreviewColor(c) {
  return /^(#[0-9a-fA-F]{3,8}|rgba?\([^)]{1,40}\)|hsla?\([^)]{1,40}\))$/.test(String(c || '')) ? c : '';
}
// safePreviewImage accepts the JPEG swatch the server stored.
// Anything else is dropped so the page does not load the full theme picture.
function safePreviewImage(url) {
  url = String(url || '');
  if (url.length > 70000 || !/^data:image\/jpeg;base64,[A-Za-z0-9+/]+={0,2}$/.test(url)) return '';
  return url;
}
// skinPreview is the theme name on the server's swatch.
// The image keeps the pixel size the server stored, so the box matches the picture.
function skinPreview(name, id) {
  var sw = templateSwatch[id];
  var color = sw ? safePreviewColor(sw.color) : '';
  var ink = sw ? safePreviewColor(sw.ink) : '';
  var img = sw ? safePreviewImage(sw.image) : '';
  if (!color && !ink && !img) return '<p class="skin-name">' + esc(name) + '</p>';
  var style = '';
  if (color) style += 'background-color:' + color + ';';
  if (ink) style += 'color:' + ink + ';';
  var attr = style ? ' style="' + style + '"' : '';
  if (!img) return '<div class="skin-swatch plain"' + attr + '><span>' + esc(name) + '</span></div>';
  var w = Math.round(Number(sw.width) || 0);
  var h = Math.round(Number(sw.height) || 0);
  var ratio = (w >= 1 && h >= 1 && w <= 4096 && h <= 4096) ? ' style="aspect-ratio:' + w + ' / ' + h + '"' : '';
  return '<div class="skin-swatch"' + attr + '><img alt="" src="' + esc(img) + '"' + ratio + '><span>' + esc(name) + '</span></div>';
}
// communityItemReportRows flattens the moderator-only metadata already held in
// the local state. Only communities this peer runs are included; archived item
// bodies are never requested just to decorate a report.
function communityItemReportRows(kind) {
  var rows = [];
  var communities = {};
  ((state && state.communities) || []).forEach(function (c) {
    if (c && c.creator && c.id) communities[c.id] = c.name || c.id;
  });
  var all = (state && state.community_items) || {};
  Object.keys(all).forEach(function (cid) {
    if (!communities[cid]) return;
    var data = all[cid] || {};
    (data[kind + '_reports'] || []).forEach(function (row) {
      if (!row || !row.item_id || !row.peer_id || (row.kind && row.kind !== kind)) return;
      rows.push({
        community_id: cid,
        community: communities[cid],
        kind: kind,
        item_id: row.item_id,
        peer_id: row.peer_id,
        at: row.at
      });
    });
  });
  // Keep each community's reports newest first, as the Wall report list does.
  rows.sort(function (a, b) {
    if (a.community_id !== b.community_id) return a.community_id < b.community_id ? -1 : 1;
    return Number(b.at || 0) - Number(a.at || 0);
  });
  return rows;
}
// communityItemReportItem finds the active, already decrypted item. If it is
// absent, the report remains actionable but its body is not fabricated.
function communityItemReportItem(row) {
  var all = (state && state.community_items) || {};
  var data = all[row.community_id] || {};
  var items = data[row.kind] || [];
  for (var i = 0; i < items.length; i++) {
    if (items[i] && items[i].id === row.item_id) return items[i];
  }
  return null;
}
// communityItemReportBody renders only content the local client has already
// decrypted. Poll options are read-only here; voting stays in the item tab.
function communityItemReportBody(item, kind) {
  if (kind === 'poll') {
    var poll = '<h3 class="poll-title">' + esc(item.body || '') + '</h3>';
    if (item.options && item.options.length) {
      poll += '<ul class="poll-options-list">';
      item.options.forEach(function (option) {
        poll += '<li class="poll-option">' + esc(option) + '</li>';
      });
      poll += '</ul>';
    }
    return poll;
  }
  var title = item.title || item.body || '';
  var idea = '<h3 class="poll-title">' + esc(title) + '</h3>';
  if (item.title && item.body) {
    idea += '<div class="text rich">' + renderWallBody(String(item.body)) + '</div>';
  }
  return idea;
}
// communityItemReportCard is the community-item counterpart of reportCard.
// Anonymous ideas use the generic avatar and never reveal their creator.
function communityItemReportCard(row, withActions) {
  var kind = row.kind === 'idea' ? 'idea' : 'poll';
  var community = row.community_id || '';
  var item = communityItemReportItem(row);
  var key = 'item|' + community + '|' + kind + '|' + row.item_id + '|' + row.peer_id + '|' + String(row.at || 0);
  var opened = reportsUnfolded[key] ? ' open' : '';
  var sentenceKey = kind === 'poll' ? 'reports_line_poll' : 'reports_line_idea';
  var title = item ? (kind === 'poll' ? item.body : (item.title || item.body)) : '';
  title = String(title || short(row.item_id)).replace(/\s+/g, ' ').trim();
  if (title.length > 80) title = title.slice(0, 79) + '…';
  var sentence = String(T[sentenceKey] || '').replace('{title}', title).replace('{who}', reportWho(row.peer_id, '', community)).replace('{when}', templateWhen(row.at));
  var poster = '';
  var body = '<p>' + esc(T.reports_item_missing || T.reports_missing || '') + '</p>';
  if (item) {
    if (item.anonymous) {
      poster = '<div class="poster">' + communityItemAvatar(item, community) + '<span>' + esc(T.anonymous_idea || '') + '</span></div>';
    } else if (item.creator) {
      poster = '<div class="poster">' + communityItemAvatar(item, community) + '<span>' + esc(communityItemAuthor(item, community)) + '</span></div>';
    } else {
      poster = '<p class="poster unknown">' + esc(T.reports_author_unknown || '') + '</p>';
    }
    body = communityItemReportBody(item, kind);
  }
  var actions = '';
  if (withActions) {
    actions = '<div class="msg-actions"><button type="button" class="action-button action-secondary" data-report="ignore" data-item-kind="' + esc(kind) + '" data-item-id="' + esc(row.item_id) + '" data-community="' + esc(community) + '">' + esc(T.report_ignore || '') + '</button></div>';
  }
  return '<details data-key="' + esc(key) + '"' + opened + '><summary><span class="report-head">'
    + avatarMarkup(row.peer_id, '', community) + '<span>' + esc(sentence) + '</span></span></summary>'
    + '<div class="report-body">' + poster + body + actions + '</div></details>';
}
// paintReports shows the moderator's report list beside the terms button.
// Wall, community-item and theme reports are separate sections. Each row is
// folded: the summary names the kind, the reporter and the date. The reported
// element is inside, under that person's avatar. Only the newest page of each
// section is painted. The first opened row has the actions allowed for its kind.
function paintReports() {
  var open = document.getElementById('reports-open');
  var box = document.getElementById('reports-box');
  var list = document.getElementById('reports-list');
  if (!open || !box || !list) return;
  var mod = !!(state && state.moderator);
  var themeMod = !!(state && state.theme_moderator);
  open.hidden = !(mod || themeMod);
  if (!(mod || themeMod)) reportsOpen = false;
  var rows = (mod && state && state.reports) || [];
  var themes = (themeMod && templateThemeReports) || [];
  var polls = (mod && communityItemReportRows('poll')) || [];
  var ideas = (mod && communityItemReportRows('idea')) || [];
  var pending = !!(rows.length || themes.length || polls.length || ideas.length);
  paintAttention(open, pending, reportsOpen);
  box.hidden = !reportsOpen;
  if (!reportsOpen) return;
  list.querySelectorAll('details[open][data-key]').forEach(function (d) {
    reportsUnfolded[d.getAttribute('data-key')] = true;
  });
  if (!pending) {
    list.textContent = T.reports_empty || '';
    return;
  }
  function reportActions(attrs) {
    return '<div class="msg-actions"><button type="button" class="action-button action-secondary" data-report="ignore" ' + attrs + '>' + esc(T.report_ignore || '') + '</button> '
      + '<button type="button" class="action-button action-danger" data-report="censor" ' + attrs + '>' + esc(T.report_censor || '') + '</button></div>';
  }
  // reportCard is one folded report. The summary stays visible.
  function reportCard(key, skin, peer, person, stored, when, body, actions, community, hostile) {
    var kind = skin ? 'skin' : 'post';
    var opened = reportsUnfolded[key] ? ' open' : '';
    var skinAttr = skin ? ' data-skin="' + esc(skin) + '"' : '';
    return '<details data-key="' + esc(key) + '"' + skinAttr + opened + '><summary><span class="report-head">'
      + avatarMarkup(peer, '', community) + '<span>' + esc(reportSentence(kind, peer, person, stored, when, community)) + '</span>' + hostileMark(null, person, community, hostile) + '</span></summary>'
      + '<div class="report-body">' + posterChip(kind, person, stored, community) + body + (actions || '') + '</div></details>';
  }
  function moreButton(which, rest) {
    var n = Math.min(reportsPageSize, rest);
    return '<p><button type="button" class="action-button action-secondary" data-reports-more="' + which + '">' + esc(String(T.reports_more || '').replace('{n}', String(n))) + '</button></p>';
  }
  // itemSection paints one community-item kind with the same folded cards and
  // eight-row pagination as the Wall and theme sections.
  function itemSection(kind, reports) {
    var shown = reportsShown[kind] || reportsPageSize;
    var visible = reports.slice(0, shown);
    var label = kind === 'poll' ? T.reports_polls : T.reports_ideas;
    var html = '<h3>' + esc(label || '') + '</h3>';
    var seen = {};
    visible.forEach(function (r) { if (r && r.community_id) seen[r.community_id] = true; });
    var many = Object.keys(seen).length > 1;
    var last = '';
    var acted = {};
    visible.forEach(function (r) {
      if (!r) return;
      if (many && r.community_id !== last) {
        html += '<h4>' + esc(r.community || r.community_id || '') + '</h4>';
        last = r.community_id;
      }
      var target = r.community_id + '|' + r.kind + '|' + r.item_id;
      var withActions = !acted[target];
      if (withActions) acted[target] = true;
      html += communityItemReportCard(r, withActions);
    });
    if (reports.length > visible.length) html += moreButton(kind, reports.length - visible.length);
    return html;
  }
  var html = '';
  if (rows.length) {
    html += '<h3>' + esc(T.reports_wall || '') + '</h3>';
    var shown = reportsShown.wall || reportsPageSize;
    var visible = rows.slice(0, shown);
    var seen = {};
    visible.forEach(function (r) { if (r && r.id) seen[r.id] = true; });
    var many = Object.keys(seen).length > 1;
    var last = null;
    var acted = {};
    visible.forEach(function (r) {
      if (!r) return;
      if (many && r.id !== last) {
        html += '<h4>' + esc(r.community || r.id || '') + '</h4>';
        last = r.id;
      }
      var when = templateWhen(r.at);
      var body = r.text ? '<div class="text rich">' + renderWallBody(String(r.text)) + '</div>' : '<p>' + esc(T.reports_missing || '') + '</p>';
      var target = String(r.id || '') + '|' + String(r.ts || 0);
      var actions = '';
      if (r.id && r.ts && !acted[target]) {
        acted[target] = true;
        actions = reportActions('data-community="' + esc(r.id) + '" data-ts="' + esc(String(r.ts)) + '"');
      }
      html += reportCard('wall|' + target + '|' + String(r.peer || ''), '', r.peer, r.author, r.name, when, body, actions, r.id, r.name_hostile);
    });
    if (rows.length > visible.length) html += moreButton('wall', rows.length - visible.length);
  }
  if (polls.length) html += itemSection('poll', polls);
  if (ideas.length) html += itemSection('idea', ideas);
  if (themes.length) {
    html += '<h3>' + esc(T.reports_themes || '') + '</h3>';
    var shownThemes = reportsShown.theme || reportsPageSize;
    var visibleThemes = themes.slice(0, shownThemes);
    var dropped = {};
    visibleThemes.forEach(function (r) {
      if (!r || !r.id) return;
      var actions = '';
      if (!dropped[r.id]) {
        dropped[r.id] = true;
        actions = reportActions('data-theme="' + esc(r.id) + '"');
      }
      var name = String(r.name || r.id);
      html += reportCard('skin|' + r.id + '|' + String(r.peer || ''), r.id, r.peer, themeUploader(r.id, r), '', templateWhen(r.at), skinPreview(name, r.id), actions, '', false);
    });
    if (themes.length > visibleThemes.length) html += moreButton('theme', themes.length - visibleThemes.length);
  }
  if (list.innerHTML !== html) list.innerHTML = html;
}
// communityItemAuthor never reveals the creator of an anonymous idea.
function communityItemAuthor(item, community) {
  if (item.anonymous) return T.anonymous_idea || 'Anonyme';
  return authorName(item.creator || item.id, '', community);
}
// communityItemAvatar uses the Wall avatar renderer without exposing the
// creator of an anonymous idea. The fixed id cannot match a peer profile.
function communityItemAvatar(item, community) {
  if (item.anonymous) return avatarMarkup('anonymous-idea', '', community);
  return avatarMarkup(item.creator || item.id, '', community);
}
// communityItemActions shows only actions allowed by the server-side role and
// ownership checks. Archives are read-only except for a permitted deletion.
function communityItemActions(item, kind, archived, moderator) {
  var actions = '';
  if (!archived && !item.mine) {
    actions += '<button type="button" class="action-button action-report" data-item-report="1" data-kind="' + kind + '" data-id="' + esc(item.id) + '">' + esc(T.report_item || '') + '</button> ';
  }
  if (item.mine || moderator) {
    if (!archived) {
      actions += '<button type="button" class="action-button action-primary" data-item-action="archive" data-kind="' + kind + '" data-id="' + esc(item.id) + '">' + esc(T.item_archive || '') + '</button> ';
    }
    actions += '<button type="button" class="action-button action-danger" data-item-action="delete" data-kind="' + kind + '" data-id="' + esc(item.id) + '">' + esc(T.item_delete || '') + '</button>';
  }
  return actions;
}
// communityItemPollResults counts one current vote per member and returns the
// option list separately from the withdrawal control, so the caller can keep
// withdrawal beside the other action buttons. Archived polls show no controls.
function communityItemPollResults(item, responses, archived) {
  var options = item.options || [];
  if (!options.length) return {html: '', withdraw: ''};
  var counts = options.map(function () { return 0; });
  var mine = null;
  var seen = {};
  (responses || []).forEach(function (r) {
    if (r.item_id !== item.id || seen[r.peer_id]) return;
    seen[r.peer_id] = true;
    if (typeof r.vote === 'number' && r.vote >= 0 && r.vote < counts.length) {
      counts[r.vote]++;
      if (state && r.peer_id === state.self) mine = r.vote;
    }
  });
  // One option per line makes long choices readable and leaves room for the
  // vote count and the selected-option marker.
  var html = '<ul class="poll-options-list">';
  options.forEach(function (option, i) {
    var label = esc(option) + ' <span class="meta">(' + counts[i] + ')</span>';
    html += '<li class="poll-option' + (mine === i ? ' mine' : '') + '">';
    if (archived) {
      html += label;
    } else {
      html += '<button type="button" class="ghost poll-option hover-border' + (mine === i ? ' mine' : '') + '" data-poll-vote="' + i + '" data-kind="poll" data-id="' + esc(item.id) + '">' + label + '</button>';
    }
    html += '</li>';
  });
  html += '</ul>';
  var withdraw = '';
  if (!archived && mine !== null) {
    withdraw = '<button type="button" class="action-button action-secondary poll-withdraw" data-poll-vote="-1" data-kind="poll" data-id="' + esc(item.id) + '">' + esc(T.vote_clear || '') + '</button>';
  }
  return {html: html, withdraw: withdraw};
}
// communityItemReactionResults shows one current emoji reaction per member.
// The picker is available only for active ideas; archives show counts only.
function communityItemReactionResults(item, responses, archived, community) {
  // Convert the flat encrypted response list to the same reactions map used by
  // the Wall, then call the very same renderer and styles.
  var reactions = {};
  var seen = {};
  (responses || []).forEach(function (r) {
    if (r.item_id !== item.id || !r.on || seen[r.peer_id]) return;
    seen[r.peer_id] = true;
    if (!reactions[r.emoji]) reactions[r.emoji] = [];
    reactions[r.emoji].push(r.peer_id);
  });
  return reactionBar({reactions: reactions, ts: item.id}, {scope: 'idea', id: item.id, community: community, archived: archived});
}
function communityItemHTML(item, kind, archived, moderator, community, responses) {
  var when = item.created_at ? new Date(item.created_at * 1000).toLocaleString() : '';
  var stamp = when ? '<time>' + esc(when) + '</time>' : '';
  var reports = item.report_count ? '<span class="meta">' + esc(T.reports || '') + ' (' + esc(item.report_count) + ')</span>' : '';
  var results = '';
  var withdraw = '';
  if (kind === 'poll') {
    var pollResults = communityItemPollResults(item, responses, archived);
    results = pollResults.html;
    withdraw = pollResults.withdraw;
  } else {
    results = communityItemReactionResults(item, responses, archived, community);
  }
  var body = '';
  if (kind === 'poll') {
    body = '<h3 class="poll-title">' + esc(item.body || '') + '</h3>';
  } else {
    // The client derives a title from the first sentence/paragraph when the
    // idea has no explicit title. The remaining body is rendered separately,
    // so the title never duplicates the idea text.
    var title = item.title || item.body || '';
    body = '<h3 class="poll-title">' + esc(title) + '</h3>';
    if (item.title && item.body) {
      body += '<div class="text rich">' + renderWallBody(String(item.body)) + '</div>';
    }
  }
  var avatar = communityItemAvatar(item, community);
  return '<article class="post community-item">' + avatar + '<div class="post-body"><div class="msg-head"><span class="who">' + esc(communityItemAuthor(item, community)) + '</span>' + stamp + '</div>'
    + body + results + reports
    + '<div class="msg-actions action-row">' + withdraw + communityItemActions(item, kind, archived, moderator) + '</div></div></article>';
}
// paintCommunityItems paints active counts in the tabs and keeps archive views
// separate. A normal state refresh never changes the archive visibility flag.
function paintCommunityItems() {
  if (!communityItemsEnabled()) {
    document.querySelectorAll('[data-tab="polls"],[data-tab="ideas"]').forEach(function (btn) { btn.hidden = true; });
    document.getElementById('panel-polls').hidden = true;
    document.getElementById('panel-ideas').hidden = true;
    if (tab === 'polls' || tab === 'ideas') showTab('wall');
    return;
  }
  document.querySelectorAll('[data-tab="polls"],[data-tab="ideas"]').forEach(function (btn) { btn.hidden = false; });
  var cid = currentCommunity();
  if (communityItemArchiveCommunity !== cid) {
    communityItemArchiveCommunity = cid;
    communityItemArchiveVisible = {poll: false, idea: false};
  }
  var none = !cid;
  var data = (state && state.community_items && state.community_items[cid]) || {};
  var moderator = isCreator();
  ['poll', 'idea'].forEach(function (kind) {
    var panel = kind === 'poll' ? 'polls' : 'ideas';
    var tabName = panel;
    var count = Number(data[kind + '_count']) || 0;
    var button = document.querySelector('[data-tab="' + tabName + '"]');
    if (button) button.textContent = (T['tab_' + tabName] || tabName) + ' (' + count + ')';
    var empty = document.getElementById(panel + '-empty');
    empty.hidden = !none;
    empty.textContent = none ? (T.no_community || '') : '';
    document.getElementById('form-' + kind).hidden = none;
    document.getElementById(panel + '-composer').hidden = none;
    var showArchives = communityItemArchiveVisible[kind] && data[kind + '_archives_loaded'];
    var items = showArchives ? (data[kind + '_archives'] || []) : (data[kind] || []);
    var responseKey = kind === 'poll' ? 'poll_votes' : 'idea_reactions';
    var responses = showArchives ? (data[responseKey + '_archives'] || []) : (data[responseKey] || []);
    var html = items.map(function (item) {
      return communityItemHTML(item, kind, showArchives, moderator, cid, responses);
    }).join('');
    if (!items.length) {
      var emptyKey = showArchives ? 'no_archives' : (kind === 'poll' ? 'no_polls' : 'no_ideas');
      html = '<p class="help">' + esc(T[emptyKey] || '') + '</p>';
    }
    var list = document.getElementById(panel + '-list');
    var listCommunity = list.dataset.community || '';
    var pendingHere = communityItemBusy[kind] > 0 && communityItemBusyCommunity[kind] === cid;
    if (!pendingHere || listCommunity !== cid) {
      if (list.innerHTML !== html) list.innerHTML = html;
      list.dataset.community = cid;
    }
    if (pendingHere && listCommunity !== cid) {
      list.querySelectorAll('[data-poll-vote], [data-item-action], [data-item-report], [data-reaction]').forEach(function (control) {
        control.disabled = true;
      });
    }
    var archiveButton = document.querySelector('[data-community-archives="' + kind + '"]');
    archiveButton.hidden = none;
    archiveButton.textContent = showArchives ? (T.items_active || '') : (T.archives || '');
  });
}
function paint() {
  if (!state) return;
  chooseHome();
  paintTerms();
  paintReports();
  paintBanner();
  fillSearchKinds();
  paintIndex();
  paintFiles();
  paintIndexMemory();
  paintExposure();
  paintSettings();
  paintChats();
  paintCommunityItems();
  paintCommunityItemSync('poll');
  paintCommunityItemSync('idea');
  syncFormPending();
  paintTransfers();
  softenMainPanels();
}
// translucentColor keeps the color chosen by the appearance and only lowers
// its opacity, so an uploaded theme still tints the main panels.
function translucentColor(raw, alpha) {
  var value = String(raw || '').trim();
  var match = value.match(/^rgba?\(\s*([\d.]+)[,\s]+([\d.]+)[,\s]+([\d.]+)(?:\s*[,\/]\s*([\d.]+%?))?\s*\)$/i);
  if (!match) return '';
  var current = match[4] == null ? 1 : (String(match[4]).indexOf('%') >= 0 ? Number(match[4]) / 100 : Number(match[4]));
  if (!(current > 0)) return '';
  return 'rgba(' + match[1] + ', ' + match[2] + ', ' + match[3] + ', ' + alpha + ')';
}
// softenMainPanels lets a little of the theme show through the main panels.
// It reads the color the appearance already painted and only lowers that
// opacity. A page rule must not replace the theme fill first.
// Nested chat surfaces are included so an opaque inner block does not hide
// the panel. The slash-command list keeps the theme color the same way.
// Dialogs, banners, and fields stay as the theme painted them.
function softenMainPanels() {
  var alpha = 0.75;
  document.querySelectorAll('section.card, details.dropdown, .chat, .people, .thread, .composer, .preview, #cmd-pop').forEach(function (panel) {
    var next = translucentColor(getComputedStyle(panel).backgroundColor, alpha);
    if (next) panel.style.backgroundColor = next;
  });
}
var stateGen = 0;
var uiLocalFailures = 0;
var seenTemplateStamp = '';
var seenUIInstance = '';
// setUIDisconnected changes only the local-page banner. A remote f2f server
// failure has its own banner and must not be presented as a stopped client.
function setUIDisconnected(on) {
  var el = document.getElementById('ui-disconnected');
  if (el) el.hidden = !on;
}
function noteUILocalFailure() {
  uiLocalFailures++;
  // One transient failure is not enough: the next tick may simply be late.
  if (uiLocalFailures >= 2) setUIDisconnected(true);
}
function noteUILocalSuccess() {
  uiLocalFailures = 0;
  setUIDisconnected(false);
}
async function tick() {
  var gen = ++stateGen;
  try {
    var r = await fetch('/state', {cache: 'no-store'});
    if (!r.ok) {
      if (gen === stateGen && r.status !== 401 && r.status !== 403) noteUILocalFailure();
      return;
    }
    var next = await r.json();
    if (gen !== stateGen) return;
    // A new client process has a new UI instance. Reload the entire page so
    // the embedded HTML, JavaScript and CSS all come from that process.
    if (next.ui_instance) {
      if (seenUIInstance && seenUIInstance !== next.ui_instance) {
        location.reload();
        return;
      }
      seenUIInstance = next.ui_instance;
    }
    noteUILocalSuccess();
    state = next;
    if (next.template_stamp) {
      if (seenTemplateStamp && seenTemplateStamp !== next.template_stamp) {
        try { sessionStorage.setItem('f2f-theme-updated', '1'); } catch (e) {}
        location.reload();
        return;
      }
      seenTemplateStamp = next.template_stamp;
    }
    paint();
  } catch (e) {
    if (gen === stateGen) noteUILocalFailure();
  }
}
document.getElementById('terms-open').addEventListener('click', function () {
  termsRead = true;
  reportsOpen = false;
  exposureOpen = false;
  paintTerms();
  paintReports();
  paintExposure();
});
document.getElementById('reports-open').addEventListener('click', function () {
  reportsOpen = true;
  termsRead = false;
  exposureOpen = false;
  paintTerms();
  paintReports();
  paintExposure();
});
document.getElementById('exposure-open').addEventListener('click', function () {
  exposureOpen = true;
  reportsOpen = false;
  termsRead = false;
  paintTerms();
  paintReports();
  paintExposure();
});
document.getElementById('reports-close').addEventListener('click', function () {
  reportsOpen = false;
  resetReportWindow();
  paintReports();
});
document.getElementById('exposure-close').addEventListener('click', function () {
  exposureOpen = false;
  paintExposure();
});
document.getElementById('terms-close').addEventListener('click', function () {
  termsRead = false;
  paintTerms();
});
document.getElementById('terms-accept').addEventListener('click', function () {
  fetch('/terms-accept', { method: 'POST' }).then(function (r) { if (r.ok) tick(); });
});
async function loadBrowse(path) {
  var r = await fetch('/browse' + (path ? ('?path=' + encodeURIComponent(path)) : ''));
  var t = await r.text();
  if (!r.ok) { notice(t); return; }
  var d = JSON.parse(t);
  browsePath = d.path || '';
  browseParent = d.parent || '';
  document.getElementById('browse-path').textContent = browsePath;
  document.getElementById('browse-up').disabled = !browseParent;
  var ul = document.getElementById('browse-list');
  ul.innerHTML = (d.dirs || []).map(function (dir) {
    return '<li><button type="button" data-dir="' + esc(dir.path) + '">' + esc(dir.name) + '</button></li>';
  }).join('') || '<li class="help">—</li>';
}
document.querySelectorAll('[data-tab]').forEach(function (btn) {
  btn.addEventListener('click', function () { showTab(btn.dataset.tab); });
});
document.getElementById('docs-link').addEventListener('click', function () {
  showTab('docs');
});
document.getElementById('panel-settings').addEventListener('click', function (ev) {
  var info = ev.target.closest && ev.target.closest('summary .info');
  if (info) ev.preventDefault();
});
document.getElementById('panel-transfers').addEventListener('click', function (ev) {
  var info = ev.target.closest && ev.target.closest('summary .info');
  if (info) ev.preventDefault();
  var openDownload = ev.target.closest && ev.target.closest('[data-open-download]');
  if (openDownload) {
    postJSON('/open-download-folder', {name: openDownload.dataset.openDownload}).catch(function (e) { notice(e.message); });
    return;
  }
  var act = ev.target.closest && ev.target.closest('[data-transfer]');
  if (!act) return;
  postJSON('/download-control', {action: act.dataset.transfer, peer: act.dataset.peer, name: act.dataset.name, hash: act.dataset.hash || ''}).then(function () { tick(); }).catch(function (e) { notice(e.message); });
});
var settingsOpenKey = 'f2f-settings-open';
function saveSettingsOpen() {
  var open = [];
  document.querySelectorAll('#panel-settings details[data-section]').forEach(function (d) {
    if (d.open) open.push(d.dataset.section);
  });
  try { localStorage.setItem(settingsOpenKey, JSON.stringify(open)); } catch (e) {}
}
function restoreSettingsOpen() {
  var open = [];
  try { open = JSON.parse(localStorage.getItem(settingsOpenKey) || '[]'); } catch (e) { open = []; }
  if (!open || !open.forEach) return;
  document.querySelectorAll('#panel-settings details[data-section]').forEach(function (d) {
    d.open = open.indexOf(d.dataset.section) >= 0;
  });
}
document.getElementById('panel-settings').addEventListener('toggle', function (ev) {
  if (ev.target && ev.target.dataset && ev.target.dataset.section) saveSettingsOpen();
}, true);
restoreSettingsOpen();
let docsReady = false;
// docsTopAfter is the window scroll, in pixels, that reveals the back-to-top button.
var docsTopAfter = 128;
// docsPanelOpen reports whether the documentation panel is the visible page.
function docsPanelOpen() {
  var panel = document.getElementById('panel-docs');
  return !!(panel && !panel.hidden);
}
// scrollDocsTop returns the documentation view to the top of the window.
// The article itself is not a scroll container, so resetting its scrollTop does nothing.
function scrollDocsTop() {
  window.scrollTo(0, 0);
  document.documentElement.scrollTop = 0;
  document.body.scrollTop = 0;
  paintDocsTop();
}
// paintDocsTop shows the back-to-top button only while a scrolled guide is open.
function paintDocsTop() {
  var btn = document.getElementById('docs-top');
  if (!btn) return;
  var y = window.scrollY || document.documentElement.scrollTop || 0;
  btn.hidden = !(docsPanelOpen() && y > docsTopAfter);
}
async function loadDoc(id) {
  var body = document.getElementById('docs-body');
  if (!id) { body.innerHTML = ''; scrollDocsTop(); return; }
  var r = await fetch('/manual?id=' + encodeURIComponent(id));
  if (!r.ok) { body.textContent = T.docs_missing || ''; scrollDocsTop(); return; }
  body.innerHTML = await r.text();
  scrollDocsTop();
}
async function loadDocs() {
  if (docsReady) return;
  var missing = document.getElementById('docs-missing');
  var chooser = document.getElementById('docs-chooser');
  var sel = document.getElementById('docs-pick');
  try {
    var r = await fetch('/manual');
    if (!r.ok) throw new Error('manual');
    var list = await r.json();
    if (!list || !list.length) {
      missing.hidden = false;
      missing.textContent = T.docs_missing || '';
      chooser.hidden = true;
      return;
    }
    docsReady = true;
    missing.hidden = true;
    chooser.hidden = false;
    // The menu follows the audience folders. Titles stay alphabetical inside a section.
    // The tab still opens on README.md.
    var html = '';
    var section = '';
    list.forEach(function (d) {
      var group = d.group || '';
      if (!group && section) {
        html += '</optgroup>';
        section = '';
      } else if (group && group !== section) {
        if (section) html += '</optgroup>';
        html += '<optgroup label="' + esc(d.group_label || group) + '">';
        section = group;
      }
      html += '<option value="' + esc(d.id) + '">' + esc(d.title) + '</option>';
    });
    if (section) html += '</optgroup>';
    sel.innerHTML = html;
    var preferred = 'README.md';
    Array.prototype.forEach.call(sel.options, function (o) {
      if (o.value === preferred) sel.value = preferred;
    });
    loadDoc(sel.value);
  } catch (e) {
    missing.hidden = false;
    missing.textContent = T.docs_missing || '';
    chooser.hidden = true;
  }
}
document.getElementById('docs-pick').addEventListener('change', function () {
  loadDoc(this.value);
});
document.getElementById('docs-top').addEventListener('click', function () {
  scrollDocsTop();
});
window.addEventListener('scroll', paintDocsTop, {passive: true});
document.addEventListener('keydown', function (ev) {
  if (ev.key !== 'Home' || ev.altKey || ev.ctrlKey || ev.metaKey || ev.shiftKey) return;
  if (!docsPanelOpen()) return;
  var tag = (ev.target && ev.target.tagName) || '';
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || (ev.target && ev.target.isContentEditable)) return;
  ev.preventDefault();
  scrollDocsTop();
});
document.getElementById('docs-body').addEventListener('click', function (ev) {
  var a = ev.target.closest && ev.target.closest('a[data-doc]');
  if (!a) return;
  ev.preventDefault();
  var id = a.getAttribute('data-doc') || '';
  var sel = document.getElementById('docs-pick');
  var found = false;
  Array.prototype.forEach.call(sel.options, function (o) { if (o.value === id) found = true; });
  if (!found) return;
  sel.value = id;
  loadDoc(id);
});
document.getElementById('form-server').addEventListener('submit', function (ev) {
  ev.preventDefault();
  postFormJSON(ev.target, '/set-server', {url: document.getElementById('server-url').value}).then(function () { notice(T.saved, 'ok'); tick(); }).catch(function (e) { notice(e.message); });
});
document.getElementById('git-auto').addEventListener('change', function () {
  var box = this;
  var install = document.getElementById('git-auto-install');
  if (install) {
    install.disabled = !box.checked;
    if (!box.checked) install.checked = false;
  }
  postJSON('/git-auto', {enabled: box.checked}).then(function () { notice(T.saved, 'ok'); tick(); }).catch(function (e) { box.checked = !box.checked; if (install) { install.disabled = !box.checked; } notice(e.message); });
});
document.getElementById('git-auto-install').addEventListener('change', function () {
  var box = this;
  var check = document.getElementById('git-auto');
  if (!check || !check.checked) {
    box.checked = false;
    box.disabled = true;
    return;
  }
  postJSON('/git-auto', {install: box.checked}).then(function () { notice(T.saved, 'ok'); tick(); }).catch(function (e) { box.checked = !box.checked; notice(e.message); });
});
document.getElementById('update-channel-select').addEventListener('change', function () {
  var sel = this;
  sel.dataset.hold = '1';
  postJSON('/update-channel', {channel: sel.value}).then(function () {
    sel.dataset.hold = '';
    notice(T.saved, 'ok');
    tick();
  }).catch(function (e) {
    sel.dataset.hold = '';
    notice(e.message);
    tick();
  });
});
function field(form, name) { return form.elements.namedItem(name).value; }
document.getElementById('lang').addEventListener('change', function () {
  var sel = this;
  var chosen = sel.value;
  if (state && chosen === state.language) return;
  sel.dataset.hold = '1';
  postJSON('/set-language', {language: chosen}).then(function () { location.reload(); }).catch(function (e) {
    sel.dataset.hold = '';
    if (state && state.language) sel.value = state.language;
    notice(e.message);
  });
});
document.getElementById('template-report').addEventListener('click', function () {
  var sel = document.getElementById('template-id');
  reportTemplate(sel ? sel.value : '');
});
document.getElementById('template-remove').addEventListener('click', function () {
  var sel = document.getElementById('template-id');
  removeTemplate(sel ? sel.value : '');
});
document.getElementById('reports-box').addEventListener('toggle', function (ev) {
  var d = ev.target;
  if (!d || !d.getAttribute) return;
  var key = d.getAttribute('data-key') || '';
  if (!d.open) {
    if (key) delete reportsUnfolded[key];
    return;
  }
  if (key) reportsUnfolded[key] = true;
  var id = d.getAttribute('data-skin') || '';
  if (!id || templateSwatch[id]) return;
  templateSwatch[id] = { pending: true };
  fetch('/template-preview?id=' + encodeURIComponent(id)).then(function (r) {
    return r.ok ? r.json() : null;
  }).then(function (sw) {
    templateSwatch[id] = sw || {};
    paintReports();
  }).catch(function () { templateSwatch[id] = {}; });
}, true);
document.getElementById('reports-box').addEventListener('click', function (ev) {
  var more = ev.target.closest && ev.target.closest('[data-reports-more]');
  if (more) {
    var which = more.getAttribute('data-reports-more') || 'wall';
    if (['wall', 'theme', 'poll', 'idea'].indexOf(which) < 0) which = 'wall';
    reportsShown[which] = (reportsShown[which] || reportsPageSize) + reportsPageSize;
    paintReports();
    return;
  }
  var btn = ev.target.closest && ev.target.closest('[data-report]');
  if (!btn) return;
  var action = btn.getAttribute('data-report') || '';
  var theme = btn.getAttribute('data-theme') || '';
  if (theme) {
    if (action === 'censor') removeTemplate(theme);
    else if (action === 'ignore') ignoreTemplate(theme);
    return;
  }
  var community = btn.getAttribute('data-community') || '';
  var itemKind = btn.getAttribute('data-item-kind') || '';
  var itemID = btn.getAttribute('data-item-id') || '';
  if (itemKind || itemID) {
    if (action === 'ignore' && community && itemID && (itemKind === 'poll' || itemKind === 'idea')) {
      communityItemPost(itemKind, '/community-items-ignore', {
        community: community, kind: itemKind, id: itemID
      }, function () { notice(T.report_ignored || '', 'ok'); }, btn);
    }
    return;
  }
  var ts = Number(btn.getAttribute('data-ts') || '0');
  if (!community || !ts) return;
  if (action === 'censor') {
    if (!window.confirm(T.report_censor_confirm || '')) return;
    postJSON('/wall-delete', {community: community, ts: ts}).then(function () {
      notice(T.report_censored || '', 'ok');
      tick();
    }).catch(function (e) { notice(e.message); });
    return;
  }
  if (action === 'ignore') {
    postJSON('/wall-ignore', {community: community, ts: ts}).then(function () {
      notice(T.report_ignored || '', 'ok');
      tick();
    }).catch(function (e) { notice(e.message); });
  }
});
document.getElementById('template-id').addEventListener('change', function () {
  var sel = this;
  var chosen = sel.value;
  var current = (state && state.template_id) || 'light';
  refreshTemplateHistory();
  refreshTemplateReports();
  if (chosen === current) return;
  sel.dataset.hold = '1';
  postJSON('/set-template', {id: chosen}).then(function () { location.reload(); }).catch(function (e) {
    sel.dataset.hold = '';
    sel.value = current;
    refreshTemplateHistory();
    notice(e.message);
  });
});
document.getElementById('form-archive').addEventListener('submit', function (ev) {
  ev.preventDefault();
  var form = ev.target;
  var fd = new FormData();
  fd.append('archive', form.archive.files[0]);
  fd.append('name', form.tname.value);
  withFormPending(form, fetch('/upload-template', {method:'POST', body: fd}).then(function (r) {
    return r.text().then(function (t) {
      if (!r.ok) throw new Error(t);
      form.reset();
      notice(t || T.saved, 'ok');
      return loadTemplates(true);
    });
  }).catch(function (e) { notice(e.message); }), document.getElementById('template-upload-wait'));
});
document.getElementById('mod-community').addEventListener('change', fillModPolicy);
document.getElementById('community-list').addEventListener('change', function (ev) {
  var box = ev.target.closest && ev.target.closest('[data-wall-lock]');
  if (box) {
    var id = box.getAttribute('data-wall-lock');
    postJSON('/wall-post', {id: id, mod_only: box.checked}).then(function () {
      if (!state.wall_mod_only) state.wall_mod_only = {};
      state.wall_mod_only[id] = box.checked;
      notice(T.saved, 'ok');
    }).catch(function (e) { box.checked = !box.checked; notice(e.message); });
    return;
  }
  box = ev.target.closest && ev.target.closest('[data-word-filter]');
  if (!box) return;
  var wid = box.getAttribute('data-word-filter');
  postJSON('/word-filter', {id: wid, enabled: box.checked}).then(function () {
    if (!state.word_filter) state.word_filter = {};
    state.word_filter[wid] = box.checked;
    notice(T.saved, 'ok');
  }).catch(function (e) { box.checked = !box.checked; notice(e.message); });
});
document.getElementById('form-mod-policy').addEventListener('submit', function (ev) {
  ev.preventDefault();
  if (!state.ollama) { notice(T.mod_policy_no_ollama || ''); return; }
  var id = document.getElementById('mod-community').value;
  var level = document.getElementById('mod-level').value;
  var prompt = document.getElementById('mod-prompt').value;
  postFormJSON(ev.target, '/mod-policy', {id: id, level: level, prompt: prompt}).then(function () {
    if (!state.mod_policies) state.mod_policies = {};
    state.mod_policies[id] = {level: level, prompt: prompt};
    notice(T.saved, 'ok');
    tick();
  }).catch(function (e) { notice(e.message); });
});
document.getElementById('form-community').addEventListener('submit', function (ev) {
  ev.preventDefault();
  var form = ev.target;
  var status = document.getElementById('powstatus');
  withFormPending(form, (async function () {
    status.textContent = T.pow_working || '…';
    var response = await fetch('/server-info');
    var info = await response.json();
    if (!info.allow_create) {
      status.textContent = T.create_disabled;
      return;
    }
    status.textContent = T.pow_working;
    await postJSON('/add-community', {name: field(form, 'name'), secret: field(form, 'secret')});
    form.reset();
    status.textContent = T.created;
    showTab('wall');
    await tick();
  })().catch(function (e) { status.textContent = e.message; }));
});
document.getElementById('invite-file').addEventListener('change', function () {
  var f = this.files[0];
  if (!f) return;
  var reader = new FileReader();
  reader.onload = function () {
    fetch('/import-invite', {method:'POST', headers:{'Content-Type':'application/json'}, body: reader.result}).then(function (r) {
      return r.text().then(function (t) { if (!r.ok) throw new Error(t); notice(T.created, 'ok'); showTab('wall'); tick(); });
    }).catch(function (e) { notice(e.message); });
  };
  reader.readAsText(f);
});
document.getElementById('community-list').addEventListener('click', function (ev) {
  var restore = ev.target.closest && ev.target.closest('[data-wall-restore]');
  if (restore) { postJSON('/wall-post', {id: restore.dataset.wallRestore, restore_peer: restore.dataset.peer}).then(function () { notice(T.saved, 'ok'); tick(); }).catch(function (e) { notice(e.message); }); return; }
  var hook = ev.target.closest && ev.target.closest('[data-hook]');
  if (hook) {
    if (hook.dataset.hook === 'off' && !confirm(T.hook_off_confirm || '')) return;
    if (hook.dataset.hook === 'rotate' && !confirm(T.hook_rotate_confirm || '')) return;
    postJSON('/hook', {id: hook.dataset.id, action: hook.dataset.hook}).then(function () { notice(T.saved, 'ok'); tick(); }).catch(function (e) { notice(e.message); });
    return;
  }
  var leave = ev.target.closest && ev.target.closest('[data-leave]');
  if (leave) {
    var q = leave.dataset.creator === '1' ? T.leave_creator_confirm : T.leave_confirm;
    q = (q || '').replace('{name}', leave.dataset.name || '');
    if (!confirm(q)) return;
    postJSON('/leave', {id: leave.dataset.leave}).then(function () {
      if (readActiveCommunity() === leave.dataset.leave) writeActiveCommunity('');
      notice(T.saved, 'ok');
      tick();
    }).catch(function (e) { notice(e.message); });
    return;
  }
  var link = ev.target.closest && ev.target.closest('[data-invite]');
  if (!link) return;
  var note = document.getElementById('invite-status');
  if (note) note.textContent = T.invite_created || '';
});
document.getElementById('browse-list').addEventListener('click', function (ev) {
  var path = ev.target.dataset && ev.target.dataset.dir;
  if (path) loadBrowse(path);
});
document.getElementById('browse-up').addEventListener('click', function () {
  if (browseParent) loadBrowse(browseParent);
});
let dlBrowsePath = '';
let dlBrowseParent = '';
let dlBrowseReady = false;
async function loadDlBrowse(path) {
  var r = await fetch('/browse' + (path ? ('?path=' + encodeURIComponent(path)) : ''));
  var t = await r.text();
  if (!r.ok) {
    if (path) { loadDlBrowse(''); return; }
    notice(t);
    return;
  }
  var d = JSON.parse(t);
  dlBrowsePath = d.path || '';
  dlBrowseParent = d.parent || '';
  var shown = document.getElementById('dl-path');
  if (shown) shown.textContent = dlBrowsePath;
  var up = document.getElementById('dl-up');
  if (up) up.disabled = !dlBrowseParent;
  var ul = document.getElementById('dl-list');
  if (ul) ul.innerHTML = (d.dirs || []).map(function (dir) {
    return '<li><button type="button" data-dir="' + esc(dir.path) + '">' + esc(dir.name) + '</button></li>';
  }).join('') || '<li class="help">—</li>';
}
document.getElementById('dl-list').addEventListener('click', function (ev) {
  var path = ev.target.dataset && ev.target.dataset.dir;
  if (path) loadDlBrowse(path);
});
document.getElementById('dl-up').addEventListener('click', function () {
  if (dlBrowseParent) loadDlBrowse(dlBrowseParent);
});
document.getElementById('dl-use').addEventListener('click', function () {
  if (!dlBrowsePath) return;
  var share = document.getElementById('dl-share').checked;
  postJSON('/download-dir', {dir: dlBrowsePath, share: share}).then(function () {
    document.getElementById('dl-status').textContent = T.saved;
    tick();
  }).catch(function (e) { document.getElementById('dl-status').textContent = e.message; });
});
document.getElementById('dl-share').addEventListener('change', function () {
  var box = this;
  box.dataset.hold = '1';
  var dir = (state && state.download_dir) || dlBrowsePath;
  var want = box.checked;
  postJSON('/download-dir', {dir: dir, share: want}).then(function () {
    if (box.checked === want) box.dataset.hold = '';
    document.getElementById('dl-status').textContent = T.saved;
    tick();
  }).catch(function (e) {
    box.dataset.hold = '';
    box.checked = !want;
    document.getElementById('dl-status').textContent = e.message;
  });
});
// commitTransferField stores one limit as soon as the field is confirmed.
// The refresh must not put the previous number back while that save is in flight.
function commitTransferField(el) {
  if (!el) return;
  var body = {};
  if (el.id === 'max-downloads' || el.id === 'max-uploads') {
    var n = parseInt(el.value, 10);
    if (!(n >= 1 && n <= 32)) {
      notice((el.id === 'max-downloads' ? T.max_downloads_help : T.max_uploads_help) || '', 'info');
      paintNumber(el, el.id === 'max-downloads' ? ((state && state.max_downloads) || 4) : ((state && state.max_uploads) || 2), true);
      return;
    }
    body[el.id === 'max-downloads' ? 'max_downloads' : 'max_uploads'] = n;
  } else if (el.id === 'upload-mbps') {
    var mbps = Number(el.value);
    if (!isFinite(mbps) || mbps !== Math.trunc(mbps) || (mbps !== 0 && mbps !== -1 && (mbps < 1 || mbps > 1024))) {
      notice(T.upload_mbps_help || '', 'info');
      paintNumber(el, (state && state.upload_mbps) || 0, true);
      return;
    }
    body.upload_mbps = mbps;
  } else {
    return;
  }
  var sent = el.value;
  el.dataset.hold = '1';
  postJSON('/settings', body).then(function () {
    if (el.value === sent) el.dataset.hold = '';
    var status = document.getElementById('dl-status');
    if (status) status.textContent = T.saved || '';
    tick();
  }).catch(function (e) {
    el.dataset.hold = '';
    notice(e.message);
    tick();
  });
}
['max-downloads', 'max-uploads', 'upload-mbps'].forEach(function (id) {
  var el = document.getElementById(id);
  if (!el) return;
  el.addEventListener('input', function () { el.dataset.hold = '1'; });
  el.addEventListener('change', function () { commitTransferField(el); });
  el.addEventListener('keydown', function (ev) {
    if (ev.key === 'Enter') { ev.preventDefault(); el.blur(); }
  });
});
document.getElementById('browse-share').addEventListener('click', function () {
  shareBrowse(false);
});
function shareBrowse(confirmed) {
  if (!browsePath) return;
  var community = document.getElementById('share-community').value;
  var comm = (state && state.communities || []).filter(function (c) { return c.id === community; })[0];
  postJSON('/add-dir', {dir: browsePath, community: comm ? comm.id : '', confirm: !!confirmed}).then(function () {
    document.getElementById('share-status').textContent = T.dir_added;
    tick();
  }).catch(function (e) {
    var msg = String(e.message || '').replace(/\s+$/, '');
    if (msg === 'confirm') {
      var ask = (T.share_broad_confirm || '').split('{dir}').join(browsePath);
      if (window.confirm(ask)) shareBrowse(true);
      return;
    }
    if (msg === 'refused') {
      document.getElementById('share-status').textContent = T.share_refused || '';
      return;
    }
    document.getElementById('share-status').textContent = e.message;
  });
}
document.getElementById('form-avatar').addEventListener('submit', function (ev) {
  ev.preventDefault();
  var form = ev.target;
  var f = form.file.files[0];
  if (!f) return;
  var waitRow = document.getElementById('avatar-wait');
  var pending = new Promise(function (resolve, reject) {
    var reader = new FileReader();
    reader.onload = function () { resolve(reader.result); };
    reader.onerror = function () { reject(reader.error || new Error('avatar read failed')); };
    reader.onabort = reader.onerror;
    reader.readAsDataURL(f);
  }).then(function (data) {
    return postJSON('/avatar', {data: data}).then(function () {
      notice(T.saved, 'ok');
      return tick();
    });
  }).catch(function (e) { notice(e.message); });
  withFormPending(form, pending, waitRow);
});
const avatarCacheRefresh = __AVATAR_CACHE_REFRESH__;
var avatarCatalogReady = false;
var avatarCatalogLoading = false;
// refreshAvatarFace reloads a portrait from the origin and displays the fresh
// bytes. A reload updates the browser cache, unlike a no-store request, so the
// next launch without debug does not resurrect the older portrait.
function refreshAvatarFace(img) {
  var url = img.dataset.avatarUrl;
  fetch(url, {cache: 'reload'}).then(function (r) {
    if (!r.ok) throw new Error('avatar');
    return r.blob();
  }).then(function (blob) {
    // Object URLs are released automatically when this page is unloaded.
    img.src = URL.createObjectURL(blob);
  }).catch(function () {
    // Do not fall back to an image that could come from the stale cache.
  });
}
// loadAvatarCatalog fills the provided portraits once the Avatar section is open.
// Faces are local images, not data URLs, so the 2-second /state poll stays small.
function loadAvatarCatalog() {
  var box = document.getElementById('avatar-picks');
  var panel = document.querySelector('details[data-section="avatar"]');
  if (!box || !panel || !panel.open || avatarCatalogReady || avatarCatalogLoading) return;
  avatarCatalogLoading = true;
  var catalogURL = '/avatar-catalog';
  // Keep the canonical URL: reload replaces its cached entry, while a nonce
  // would only create a separate entry and leave the old one untouched.
  fetch(catalogURL, {cache: avatarCacheRefresh ? 'reload' : 'default'}).then(function (r) {
    if (!r.ok) throw new Error('avatars');
    return r.json();
  }).then(function (data) {
    var sheets = (data && data.sheets) || [];
    box.innerHTML = sheets.map(function (sheet) {
      var title = T[sheet.title] || sheet.id || '';
      var cells = '';
      var nFaces = sheet.faces || 16;
      for (var n = 0; n < nFaces; n++) {
        var pick = String(sheet.id || '') + '/' + n;
        var faceURL = '/avatar-face?sheet=' + encodeURIComponent(sheet.id || '') + '&n=' + n;
        var image = avatarCacheRefresh ?
          '<img alt="" data-avatar-url="' + esc(faceURL) + '">' :
          '<img alt="" src="' + esc(faceURL) + '">';
        cells += '<button type="button" class="avatar-pick" data-avatar-pick="' + esc(pick) + '" aria-label="' + esc(title + ' ' + (n + 1)) + '">' + image + '</button>';
      }
      return '<div class="avatar-sheet"><h3>' + esc(title) + '</h3><div class="avatar-grid">' + cells + '</div></div>';
    }).join('');
    if (avatarCacheRefresh) {
      box.querySelectorAll('img[data-avatar-url]').forEach(refreshAvatarFace);
    }
    box.hidden = sheets.length === 0;
    avatarCatalogReady = true;
    paintAvatarPicks();
  }).catch(function () {
    avatarCatalogLoading = false;
  }).then(function () {
    avatarCatalogLoading = false;
  });
}
// paintAvatarPicks marks the embedded portrait currently stored, if any.
function paintAvatarPicks() {
  loadAvatarCatalog();
  var pick = (state && state.avatar_pick) || '';
  document.querySelectorAll('#avatar-picks button.avatar-pick').forEach(function (btn) {
    btn.classList.toggle('mine', !!pick && btn.dataset.avatarPick === pick);
  });
}
document.getElementById('avatar-picks').addEventListener('click', function (ev) {
  var btn = ev.target.closest('button.avatar-pick');
  if (!btn) return;
  postJSON('/avatar', {pick: btn.dataset.avatarPick}).then(function () { notice(T.saved, 'ok'); tick(); }).catch(function (e) { notice(e.message); });
});
// Hover preview of a provided portrait, at the stored picture size (96 px).
var avatarHover = document.createElement('div');
avatarHover.id = 'avatar-hover';
avatarHover.hidden = true;
avatarHover.innerHTML = '<img alt="">';
document.body.appendChild(avatarHover);
function placeAvatarHover(anchor) {
  var box = anchor.getBoundingClientRect();
  var size = 96;
  var left = box.right + 8;
  var top = box.top + (box.height - size) / 2;
  if (left + size > window.innerWidth - 8) left = box.left - size - 8;
  if (left < 8) left = 8;
  if (top < 8) top = 8;
  if (top + size > window.innerHeight - 8) top = window.innerHeight - size - 8;
  avatarHover.style.left = left + 'px';
  avatarHover.style.top = top + 'px';
}
function showAvatarHover(btn) {
  var img = btn && btn.querySelector('img');
  if (!img || !img.getAttribute('src')) return;
  avatarHover.querySelector('img').src = img.src;
  avatarHover.hidden = false;
  placeAvatarHover(btn);
}
function hideAvatarHover() {
  avatarHover.hidden = true;
}
document.getElementById('avatar-picks').addEventListener('mouseover', function (ev) {
  var btn = ev.target.closest('button.avatar-pick');
  if (btn) showAvatarHover(btn);
});
document.getElementById('avatar-picks').addEventListener('mouseout', function (ev) {
  var btn = ev.target.closest('button.avatar-pick');
  if (!btn) return;
  var next = ev.relatedTarget && ev.relatedTarget.closest ? ev.relatedTarget.closest('button.avatar-pick') : null;
  if (next === btn) return;
  hideAvatarHover();
});
document.getElementById('avatar-picks').addEventListener('focusin', function (ev) {
  var btn = ev.target.closest('button.avatar-pick');
  if (btn) showAvatarHover(btn);
});
document.getElementById('avatar-picks').addEventListener('focusout', function () {
  hideAvatarHover();
});
document.getElementById('avatar-picks').addEventListener('scroll', hideAvatarHover);
document.querySelector('details[data-section="avatar"]').addEventListener('toggle', function () {
  loadAvatarCatalog();
});
document.getElementById('form-nick').addEventListener('submit', function (ev) {
  ev.preventDefault();
  postFormJSON(ev.target, '/nickname', {name: field(ev.target, 'nick')}).then(function () { notice(T.saved, 'ok'); tick(); }).catch(function (e) { notice(e.message); });
});
document.getElementById('form-description').addEventListener('submit', function (ev) {
  ev.preventDefault();
  var area = ev.target.elements.namedItem('description');
  area.dataset.hold = '1';
  postFormJSON(ev.target, '/description', {description: area.value}).then(function () {
    area.dataset.hold = '';
    notice(T.saved, 'ok');
    tick();
  }).catch(function (e) {
    area.dataset.hold = '';
    notice(e.message);
  });
});
document.getElementById('index-pause').addEventListener('click', function () {
  var pause = this.dataset.pause === '1';
  postJSON('/index-pause', {pause: pause}).then(function () { tick(); }).catch(function (e) { notice(e.message); });
});
document.getElementById('reindex-all').addEventListener('click', function () {
  if (!window.confirm(T.reindex_all_confirm || '')) return;
  var button = this;
  var status = document.getElementById('reindex-status');
  button.disabled = true;
  postJSON('/reindex', {confirm: true}).then(function () {
    status.textContent = T.reindex_started || '';
    tick();
  }).catch(function (e) {
    var key = String(e.message || '').replace(/\s+$/, '');
    var messages = {
      confirm: T.reindex_confirm_required,
      paused: T.reindex_paused,
      'no-shares': T.reindex_no_shares,
      busy: T.reindex_busy
    };
    status.textContent = messages[key] || e.message;
    button.disabled = false;
  });
});
document.getElementById('persist-chat-outbox').addEventListener('change', function () {
  var box = this;
  var want = box.checked;
  box.dataset.hold = '1';
  postJSON('/settings', {persist_chat_outbox: want}).then(function () {
    if (box.checked === want) box.dataset.hold = '';
    notice(T.saved, 'ok');
    tick();
  }).catch(function (e) {
    box.dataset.hold = '';
    box.checked = !want;
    notice(e.message);
  });
});
document.getElementById('shared-list').addEventListener('click', function (ev) {
  var path = ev.target.dataset && ev.target.dataset.unshare;
  if (!path) return;
  postJSON('/remove-dir', {dir: path, community: ev.target.dataset.unshareCommunity || ''}).then(function () {
    document.getElementById('share-status').textContent = T.dir_removed;
    tick();
  }).catch(function (e) { document.getElementById('share-status').textContent = e.message; });
});
function onPeopleClick(ev, openPM) {
  // Keep the model switch separate from opening the bot conversation.
  if (ev.target.closest('[data-bot-profile]')) {
    if (!(state && state.ollama_expert)) return;
    botProfile = botProfile === 'expert' ? 'default' : 'expert';
    paintChats();
    return;
  }
  var act = ev.target.dataset && ev.target.dataset.act;
  var peer = (ev.target.dataset && ev.target.dataset.peer) || (ev.target.closest('[data-peer]') && ev.target.closest('[data-peer]').dataset.peer);
  if (!peer) return;
  if (act === 'connect') {
    postJSON('/connect', {community: currentCommunity(), peer: peer}).then(function (t) { notice(t || T.saved, 'ok'); tick(); }).catch(function (e) { notice(e.message); });
    return;
  }
  if (openPM) {
    selectedPM = peer;
    if (ev.currentTarget.id === 'room-people') showTab('pm');
    paintChats();
  }
}
document.getElementById('pm-people').addEventListener('click', function (ev) { onPeopleClick(ev, true); });
document.getElementById('room-people').addEventListener('click', function (ev) {
  if (ev.target.dataset && ev.target.dataset.act) { onPeopleClick(ev, false); return; }
  var peer = ev.target.closest('[data-peer]') && ev.target.closest('[data-peer]').dataset.peer;
  if (!peer) return;
  selectedPM = peer;
  showTab('pm');
});
document.getElementById('form-pm').addEventListener('submit', function (ev) {
  ev.preventDefault();
  sendChat('pm', ev.target);
});
document.getElementById('form-room').addEventListener('submit', function (ev) {
  ev.preventDefault();
  sendChat('room', ev.target);
});
function moderatorHere() {
  var id = currentCommunity();
  var list = (state && state.communities) || [];
  for (var i = 0; i < list.length; i++) {
    if (list[i].id === id) return !!list[i].creator;
  }
  return false;
}
function slashChoices(prefix) {
  var mod = moderatorHere();
  var all = [
    ['/help', 'cmd_help'],
    ['/peers', 'cmd_peers'],
    ['/status', mod ? 'cmd_status_mod' : 'cmd_status'],
    ['/diag', 'cmd_diag'],
    ['/clear', 'cmd_clear'],
    ['/info api', 'cmd_info_api'],
    ['/mute', 'cmd_mute'],
    ['/unmute', 'cmd_unmute']
  ];
  if (!mod) all.splice(3, 0, ['/claim', 'cmd_claim']);
  if (mod) {
    all.push(['/silence', 'cmd_silence']);
    all.push(['/kick', 'cmd_kick']);
    all.push(['/ban', 'cmd_ban']);
    all.push(['/unban', 'cmd_unban']);
    all.push(['/abdicate', 'cmd_abdicate']);
    all.push(['/info part', 'cmd_info_part']);
    all.push(['/info mem', 'cmd_info_mem']);
    all.push(['/info gpu', 'cmd_info_gpu']);
    all.push(['/info load', 'cmd_info_load']);
    all.push(['/info temp', 'cmd_info_temp']);
    all.push(['/info llm', 'cmd_info_llm']);
  }
  var p = String(prefix || '').toLowerCase();
  var out = [];
  for (var i = 0; i < all.length; i++) {
    if (all[i][0].indexOf(p) === 0) out.push(all[i]);
  }
  return out;
}
function isBotCommand(text) {
  var t = String(text || '').trim().toLowerCase();
  if (t === 'help' || t === '/help' || t === '/peers' || t === '/status' || t === '/diag' || t === '/clear') return true;
  if (t === '/info' || t.indexOf('/info ') === 0) return true;
  if (t === '/claim' || t.indexOf('/claim ') === 0) return true;
  return /^\/(mute|unmute|silence|kick|ban|unban|abdicate)(\s|$)/.test(t);
}
// peerActionCommand identifies a mute or moderation command and its target text.
function peerActionCommand(message) {
  var parts = String(message || '').trim().split(/\s+/);
  var action = (parts[0] || '').slice(1).toLowerCase();
  if (['mute', 'unmute', 'silence', 'kick', 'ban', 'unban', 'abdicate'].indexOf(action) < 0) return null;
  return {action: action, target: parts.slice(1).join(' ')};
}
// botBusy stays on this page until POST /bot settles. The 2s poll must not
// clear it: the reply is stored only after that call returns. One request
// at a time, so a second click cannot start another generation.
var botBusy = false;
var botForm = null;
var botLive = null; // {community, text}: a stream belongs to the community that requested it
function showBotWait(form, on) {
  var rows = document.querySelectorAll('#form-pm .bot-wait, #form-room .bot-wait');
  for (var i = 0; i < rows.length; i++) rows[i].hidden = true;
  if (!on || !state || !state.ollama) return;
  var row = form && form.querySelector('.bot-wait');
  if (row) row.hidden = false;
}
function releaseBot(form) {
  botBusy = false;
  botForm = null;
  showBotWait(form, false);
  var submit = form && form.querySelector('button[data-t="send"]');
  if (submit) submit.disabled = false;
}
function sendChat(which, form) {
  hideCmdPop();
  var field = composerText(form);
  var raw = field.value;
  var text = messageWithImage(which, raw);
  if (!String(text || '').trim()) { keepComposerFocus(field); return; }
  var modCommand = peerActionCommand(raw);
  if (modCommand && modCommand.target && moderatorHere() && ['silence', 'kick', 'ban', 'unban', 'abdicate'].indexOf(modCommand.action) >= 0) {
    var confirmText = (T.mod_cmd_confirm || '').replace('{action}', T[modCommand.action] || modCommand.action).replace('{target}', modCommand.target);
    if (!confirm(confirmText)) { keepComposerFocus(field); return; }
  }
  var done = function () { field.value = ''; clearPending(which); tick(); };
  var command = isBotCommand(raw);
  var toBot = command || (which === 'pm' && selectedPM === 'bot');
  if (botBusy && (toBot || form === botForm)) { keepComposerFocus(field); return; }
  if (toBot) {
    if (pendingImage[which]) { notice(T.image_no_bot); keepComposerFocus(field); return; }
    var clearing = String(raw || '').trim().toLowerCase() === '/clear';
    botBusy = true;
    botForm = form;
    if (!clearing) showBotWait(form, true);
    var submit = form.querySelector('button[data-t="send"]');
    if (submit) submit.disabled = true;
    keepComposerFocus(field);
    var sent = raw;
    var stay = which === 'pm' && selectedPM === 'bot';
    var profile = which === 'pm' && selectedPM === 'bot' ? botProfile : 'default';
    var botCommunity = currentCommunity();
    var botRequest = {community: botCommunity, message: command ? raw.trim() : raw, profile: profile};
    var liveStream = !command && which === 'pm' && selectedPM === 'bot';
    botLive = null;
    var replyRequest = liveStream
      ? postBotStream(botRequest, function (text) { botLive = {community: botCommunity, text: text}; paintBotStream(); })
      : postJSON('/bot', botRequest);
    replyRequest.then(function () {
      botLive = null;
      if (field.value === sent) field.value = '';
      clearPending(which);
      if (command) {
        selectedPM = 'bot';
        if (!stay) showTab('pm');
      }
      tick();
    }).catch(function (e) {
      botLive = null;
      tick();
      notice(e.message === 'context' ? (T.bot_context_kept || e.message) : e.message);
    }).then(function () { releaseBot(form); });
    return;
  }
  var body = which === 'pm'
    ? {to: selectedPM, text: text, community: currentCommunity()}
    : {community: currentCommunity(), text: text};
  postFormJSON(form, '/send', body).then(done).catch(function (e) { notice(e.message); });
  keepComposerFocus(field);
}
var cmdPop = document.getElementById('cmd-pop');
var cmdField = null;
var cmdIndex = 0;
function hideCmdPop() {
  cmdPop.hidden = true;
  cmdField = null;
}
// placeCmdPop keeps the slash-command list inside the window. The moderator
// list is taller than the space under the composer, so the menu scrolls.
function placeCmdPop(field) {
  var r = field.getBoundingClientRect();
  var margin = 8;
  var gap = 6;
  var spaceAbove = r.top - margin - gap;
  var spaceBelow = window.innerHeight - r.bottom - margin - gap;
  var above = spaceAbove >= spaceBelow;
  var room = Math.max(above ? spaceAbove : spaceBelow, 96);
  cmdPop.style.maxHeight = room + 'px';
  cmdPop.style.overflowY = 'auto';
  var height = cmdPop.offsetHeight;
  var top = above ? r.top - height - gap : r.bottom + gap;
  if (top < margin) top = margin;
  if (top + height > window.innerHeight - margin) top = Math.max(margin, window.innerHeight - margin - height);
  var left = Math.max(margin, Math.min(r.left, window.innerWidth - cmdPop.offsetWidth - margin));
  cmdPop.style.left = left + 'px';
  cmdPop.style.top = top + 'px';
}
function paintCmdPop(field) {
  var value = field.value || '';
  if (value.charAt(0) !== '/' || value.indexOf(' ') >= 0 || value.indexOf('\n') >= 0) {
    hideCmdPop();
    return;
  }
  var choices = slashChoices(value);
  if (!choices.length) { hideCmdPop(); return; }
  if (cmdField !== field) cmdIndex = 0;
  cmdField = field;
  if (cmdIndex >= choices.length) cmdIndex = 0;
  cmdPop.innerHTML = choices.map(function (row, i) {
    return '<button type="button" data-cmd="' + esc(row[0]) + '"' + (i === cmdIndex ? ' class="on"' : '') + '><code>' + esc(row[0]) + '</code><span>' + esc(T[row[1]] || '') + '</span></button>';
  }).join('');
  cmdPop.hidden = false;
  softenMainPanels();
  placeCmdPop(field);
}
function acceptCmd(cmd) {
  if (!cmdField) return;
  cmdField.value = cmd;
  cmdField.focus();
  cmdField.setSelectionRange(cmd.length, cmd.length);
  hideCmdPop();
}
['form-pm', 'form-room'].forEach(function (id) {
  var field = composerText(document.getElementById(id));
  field.addEventListener('input', function () { cmdIndex = 0; paintCmdPop(field); });
  field.addEventListener('keydown', function (ev) {
    if (cmdPop.hidden || cmdField !== field) return;
    var n = cmdPop.querySelectorAll('button').length;
    if (!n) return;
    if (ev.key === 'ArrowDown') { ev.preventDefault(); cmdIndex = (cmdIndex + 1) % n; paintCmdPop(field); }
    else if (ev.key === 'ArrowUp') { ev.preventDefault(); cmdIndex = (cmdIndex + n - 1) % n; paintCmdPop(field); }
    else if (ev.key === 'Escape') { ev.preventDefault(); hideCmdPop(); }
    else if (ev.key === 'Enter' || ev.key === 'Tab') {
      var btn = cmdPop.querySelector('button.on') || cmdPop.querySelector('button');
      if (!btn) return;
      ev.preventDefault();
      acceptCmd(btn.getAttribute('data-cmd'));
    }
  });
});
cmdPop.addEventListener('mousedown', function (ev) {
  var btn = ev.target.closest && ev.target.closest('button[data-cmd]');
  if (!btn) return;
  ev.preventDefault();
  acceptCmd(btn.getAttribute('data-cmd'));
});
document.addEventListener('click', function (ev) {
  if (cmdPop.hidden) return;
  if (ev.target.closest && ev.target.closest('#cmd-pop')) return;
  if (ev.target === cmdField) return;
  hideCmdPop();
});
document.getElementById('wall-fmt').addEventListener('click', function (ev) {
  var btn = ev.target.closest('[data-fmt]');
  if (!btn) return;
  var el = wallTextarea();
  var tick = String.fromCharCode(96);
  switch (btn.dataset.fmt) {
    case 'bold': wrapSelection(el, '**', '**'); break;
    case 'italic': wrapSelection(el, '*', '*'); break;
    case 'underline': wrapSelection(el, '__', '__'); break;
    case 'strike': wrapSelection(el, '~~', '~~'); break;
    case 'code': wrapSelection(el, tick, tick); break;
    case 'codeblock': wrapSelection(el, tick + tick + tick + '\n', '\n' + tick + tick + tick); break;
    case 'quote': prefixLines(el, '> '); break;
    case 'list': prefixLines(el, '- '); break;
    case 'table': insertTable(el); break;
    case 'spoiler': wrapSelection(el, '||', '||'); break;
    case 'link':
      var start = el.selectionStart, end = el.selectionEnd;
      var sel = el.value.slice(start, end) || (T.fmt_link_text || 'lien');
      var insert = '[' + sel + '](https://)';
      el.value = el.value.slice(0, start) + insert + el.value.slice(end);
      var urlAt = start + sel.length + 3;
      el.focus();
      el.setSelectionRange(urlAt, urlAt + 'https://'.length);
      paintWallPreview();
      break;
  }
});
wallTextarea().addEventListener('input', paintWallPreview);
// Keep the textarea's native Enter behavior, like the poll and idea forms:
// Enter inserts a newline and only the Send button submits the form.
var wallBusy = false;
document.getElementById('form-wall').addEventListener('submit', function (ev) {
  ev.preventDefault();
  if (wallBusy) return;
  if (wallBanned()) { notice(T.wall_banned || ''); return; }
  if (wallLocked()) { notice(T.wall_locked || ''); return; }
  var field = composerText(ev.target);
  var text = messageWithImage('wall', field.value);
  if (!String(text || '').trim()) return;
  var form = ev.target;
  var submit = form.querySelector('button[data-t="send"]');
  wallBusy = true;
  if (submit) submit.disabled = true;
  if (state && state.ollama) showWallWait(true);
  if (state) {
    if (!state.wall_sync) state.wall_sync = {};
    state.wall_sync[currentCommunity()] = 'wait';
    paintWallSync(currentCommunity());
  }
  postJSON('/wall', {community: currentCommunity(), text: text}).then(function (body) {
    field.value = '';
    clearPending('wall');
    tick();
    notice(body === 'warn' ? (T.wall_warned || '') : '');
  }).catch(function (e) {
    var key = e.message === 'wall_banned' ? 'wall_banned' : (e.message === 'wall_blocked' ? 'wall_blocked' : (e.message === 'wall_review_down' ? 'wall_review_down' : ''));
    notice(key ? (T[key] || e.message) : e.message);
  }).then(function () {
    wallBusy = false;
    showWallWait(false);
    if (submit) submit.disabled = false;
  });
});
document.getElementById('wall-older').addEventListener('click', function () {
  fetch('/wall-older?community=' + encodeURIComponent(currentCommunity())).then(function () { tick(); });
});
document.getElementById('wall-messages').addEventListener('click', function (ev) {
  var sp = ev.target.closest && ev.target.closest('.spoiler');
  if (sp && ev.target.tagName !== 'A') {
    sp.classList.toggle('open');
    ev.preventDefault();
    return;
  }
  var wallBtn = ev.target.closest && ev.target.closest('[data-wall]');
  if (!wallBtn) return;
  var kind = wallBtn.dataset.wall;
  postJSON('/wall-' + kind, {community: currentCommunity(), ts: Number(wallBtn.dataset.ts)}).then(function () { tick(); }).catch(function (e) { notice(e.message); });
});
document.getElementById('form-search').addEventListener('submit', function (ev) {
  ev.preventDefault();
  var kindEl = document.getElementById('search-kind');
  postFormJSON(ev.target, '/search', {query: ev.target.q.value, kind: kindEl ? kindEl.value : ''}, document.getElementById('search-wait')).then(function () { tick(); setTimeout(tick, 900); }).catch(function (e) { notice(e.message); });
});
document.getElementById('search-results').addEventListener('click', function (ev) {
  var openBtn = ev.target.closest && ev.target.closest('[data-open]');
  if (openBtn) {
    postJSON('/open-location', {path: openBtn.dataset.open}).catch(function (e) { notice(e.message); });
    return;
  }
  var all = ev.target.closest && ev.target.closest('[data-queue-recent]');
  if (all) {
    ev.preventDefault();
    var nodes = document.querySelectorAll('#search-recent [data-dl-queue]');
    var chain = Promise.resolve();
    for (var i = 0; i < nodes.length; i++) {
      (function (node) {
        chain = chain.then(function () {
          return postJSON('/download', {community: node.dataset.community, peers: [node.dataset.dlQueue], name: node.dataset.name, hash: node.dataset.hash || '', size: Number(node.dataset.size)});
        });
      })(nodes[i]);
    }
    chain.then(function () { tick(); }).catch(function (e) { notice(e.message); tick(); });
    return;
  }
  var queued = ev.target.closest && ev.target.closest('[data-dl-queue]');
  if (queued) {
    postJSON('/download', {community: queued.dataset.community, peers: [queued.dataset.dlQueue], name: queued.dataset.name, hash: queued.dataset.hash || '', size: Number(queued.dataset.size)}).then(function () { tick(); }).catch(function (e) { notice(e.message); });
    return;
  }
  var btn = ev.target.closest && ev.target.closest('[data-dl-peers]');
  if (!btn) return;
  var peers = [];
  try { peers = JSON.parse(btn.dataset.dlPeers || '[]'); } catch (e) {}
  postJSON('/download', {community: btn.dataset.community, peers: peers, name: btn.dataset.name, hash: btn.dataset.hash || '', size: Number(btn.dataset.size)}).then(function () { tick(); }).catch(function (e) { notice(e.message); });
});
document.getElementById('ctx-community').addEventListener('change', function () {
  writeActiveCommunity(this.value);
  paintChats();
});
applyTexts();
paintCommunityItems();
bindImage('pm');
bindImage('room');
bindImage('wall');
var emojiPop = document.getElementById('emoji-pop');
var emojiTarget = null;
var reactionTarget = null;
// openEmojiPopup is shared by the reaction buttons under Wall posts and idea
// posts. It is not the composer's .emoji-open control.
function openEmojiPopup(anchor) {
  emojiPop.hidden = false;
  var r = anchor.getBoundingClientRect();
  var left = Math.max(8, Math.min(r.left, window.innerWidth - emojiPop.offsetWidth - 8));
  var top = r.bottom + 6;
  if (top + emojiPop.offsetHeight > window.innerHeight) top = Math.max(8, r.top - emojiPop.offsetHeight - 6);
  emojiPop.style.left = left + 'px';
  emojiPop.style.top = top + 'px';
}
Object.keys(emojiByName).forEach(function (name) {
  var b = document.createElement('button');
  b.type = 'button';
  b.dataset.emoji = emojiByName[name];
  b.dataset.name = name;
  b.textContent = emojiByName[name];
  b.title = ':' + name + ':';
  emojiPop.appendChild(b);
});
function insertText(el, text) {
  var start = el.selectionStart;
  var end = el.selectionEnd;
  var val = el.value;
  if (start == null) { start = val.length; end = val.length; }
  el.value = val.slice(0, start) + text + val.slice(end);
  var at = start + text.length;
  el.focus();
  el.setSelectionRange(at, at);
  if (el === wallTextarea()) paintWallPreview();
}
document.addEventListener('click', function (ev) {
  var open = ev.target.closest && ev.target.closest('.emoji-open');
  if (open) {
    ev.preventDefault();
    var which = open.dataset.emojiFor;
    var field = which === 'wall' ? wallTextarea() : composerText(document.getElementById('form-' + which));
    if (emojiTarget === field && !reactionTarget && !emojiPop.hidden) { emojiPop.hidden = true; emojiTarget = null; return; }
    reactionTarget = null;
    emojiTarget = field;
    emojiPop.hidden = false;
    var r = open.getBoundingClientRect();
    var left = Math.max(8, Math.min(r.left, window.innerWidth - emojiPop.offsetWidth - 8));
    var top = r.bottom + 6;
    if (top + emojiPop.offsetHeight > window.innerHeight) top = Math.max(8, r.top - emojiPop.offsetHeight - 6);
    emojiPop.style.left = left + 'px';
    emojiPop.style.top = top + 'px';
    return;
  }
  var picked = ev.target.closest && ev.target.closest('#emoji-pop [data-emoji]');
  if (picked && reactionTarget) {
    var target = reactionTarget;
    reactionTarget = null;
    emojiPop.hidden = true;
    selectReaction(target, picked.dataset.name, picked);
    return;
  }
  if (picked && emojiTarget) { insertText(emojiTarget, picked.dataset.emoji); return; }
  if (ev.target.closest && ev.target.closest('#emoji-pop')) return;
  emojiPop.hidden = true;
  emojiTarget = null;
  reactionTarget = null;
});
// selectReaction applies one emoji choice to either a Wall post or an idea.
// Both tabs use this same function after the shared popup has opened.
function selectReaction(target, name, button) {
  if (target.scope === 'wall') {
    postJSON('/wall-react', {community: target.community, ts: Number(target.id), name: name}).then(function () { tick(); }).catch(function (e) { notice(e.message); });
    return;
  }
  var cid = target.community;
  var data = (state && state.community_items && state.community_items[cid]) || {};
  var rows = data.idea_reactions || [];
  var currently = false;
  rows.forEach(function (r) {
    if (r.item_id === target.id && r.peer_id === (state && state.self) &&
        r.emoji === name && r.on) currently = true;
  });
  communityItemPost('idea', '/community-items-react', {
    community: cid, kind: 'idea', id: target.id, emoji: name, on: !currently
  }, null, button);
}
// reactionButtons is the single entry point for both Wall and idea reaction
// buttons. The target captures the community and item at click time.
document.addEventListener('click', function (ev) {
  var button = ev.target.closest && ev.target.closest('[data-reaction]');
  if (!button) return;
  ev.preventDefault();
  ev.stopPropagation();
  var target = {
    scope: button.dataset.reactionScope,
    id: button.dataset.reactionId,
    community: button.dataset.reactionCommunity
  };
  if (button.dataset.reaction === 'add') {
    reactionTarget = target;
    emojiTarget = null;
    openEmojiPopup(button);
    return;
  }
  selectReaction(target, button.dataset.reactionName, button);
});
// communityItemPost tracks concurrent actions without blocking unrelated
// controls. The clicked control is disabled, and the list stays stable until
// the last action for this kind has finished so painting cannot resurrect it.
function communityItemPost(kind, path, body, done, button) {
  if (button && button.disabled) return;
  if (button) {
    button.dataset.actionPending = '1';
    button.disabled = true;
  }
  communityItemBusy[kind] = (communityItemBusy[kind] || 0) + 1;
  communityItemBusyCommunity[kind] = body.community;
  paintCommunityItemSync(kind);
  var form = document.getElementById('form-' + kind);
  withFormPending(form, postJSON(path, body).then(function () {
    if (done) done();
  }).catch(function (e) {
    notice(e.message);
  })).then(function () {
    if (button && button.dataset.actionPending) {
      delete button.dataset.actionPending;
      button.disabled = false;
    }
    communityItemBusy[kind] = Math.max(0, communityItemBusy[kind] - 1);
    paintCommunityItemSync(kind);
    if (communityItemBusy[kind] === 0) return tick();
  });
}
['poll', 'idea'].forEach(function (kind) {
  document.getElementById('form-' + kind).addEventListener('submit', function (ev) {
    ev.preventDefault();
    var field = composerText(ev.target);
    var text = field.value;
    if (!String(text || '').trim()) { field.focus(); return; }
    var anonymous = kind === 'idea' && ev.target.querySelector('[name="anonymous"]').checked;
    var title = kind === 'idea' ? ev.target.querySelector('[name="title"]').value : '';
    var options = [];
    if (kind === 'poll') {
      options = ev.target.querySelector('[name="options"]').value.split('\n').map(function (line) {
        return line.trim();
      }).filter(function (line) { return line.length > 0; });
      if (options.length < 2) { notice(T.poll_options_required || ''); return; }
    }
    communityItemPost(kind, '/community-items-create', {
      community: currentCommunity(), kind: kind, text: text, title: title, options: options, anonymous: anonymous
    }, function () {
      field.value = '';
      if (kind === 'poll') ev.target.querySelector('[name="options"]').value = '';
      if (kind === 'idea') {
        ev.target.querySelector('[name="anonymous"]').checked = false;
        ev.target.querySelector('[name="title"]').value = '';
      }
    });
  });
});
document.addEventListener('click', function (ev) {
  var button = ev.target.closest && ev.target.closest('[data-community-archives],[data-item-action],[data-item-report],[data-item-ignore],[data-poll-vote]');
  if (!button) return;
  ev.preventDefault();
  var kind = button.dataset.kind || button.dataset.communityArchives;
  var body = {community: currentCommunity(), kind: kind, id: button.dataset.id};
  if (button.dataset.communityArchives) {
    if (communityItemArchiveVisible[kind]) {
      communityItemArchiveVisible[kind] = false;
      paintCommunityItems();
      return;
    }
    communityItemPost(kind, '/community-items-archives', body, function () {
      communityItemArchiveVisible[kind] = true;
    }, button);
    return;
  }
  if (typeof button.dataset.pollVote !== 'undefined') {
    body.vote = Number(button.dataset.pollVote);
    communityItemPost('poll', '/community-items-vote', body, null, button);
    return;
  }
  if (button.dataset.itemAction) {
    body.action = button.dataset.itemAction;
    communityItemPost(kind, '/community-items-action', body, null, button);
    return;
  }
  if (button.dataset.itemReport) {
    communityItemPost(kind, '/community-items-report', body, null, button);
    return;
  }
  if (button.dataset.itemIgnore) {
    communityItemPost(kind, '/community-items-ignore', body, null, button);
  }
});
softenMainPanels();
tick();
setInterval(tick, 2000);
loadBrowse('');
try {
  if (sessionStorage.getItem('f2f-theme-updated')) {
    sessionStorage.removeItem('f2f-theme-updated');
    notice(T.template_updated || '', 'info');
  }
} catch (e) {}
</script>
</body>
</html>
`

// homePage is the local interface. Tests read this concatenation.
const homePage = homeCSS + homeHTML + homeJS
