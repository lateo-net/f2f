package main

// voicePageJS is the browser-side WebRTC state machine. It uses only native
// browser APIs and the authenticated local voice routes.
const voicePageJS = `const T = __TEXTS__;
const $ = function (id) { return document.getElementById(id); };
let appState = null;
let seenTemplateStamp = '';
let seenUIInstance = '';
let clientWatchBusy = false;
let chatScope = 'room';
let chatSending = false;
let chatSignature = '';
let iceServers = [];
let metadata = 'hybrid';
let voiceTranscribe = false;
let transcriptWanted = false;
let transcriptLoadSent = false;
let transcriptHeld = false;
let transcriptCallSeen = false;
let transcriptLoadAt = 0;
let transcriptEpoch = 0;
const transcriptRefreshMs = 8 * 60 * 1000;
let recordDest = null;
let recordMixer = null;
let mediaRecorder = null;
let recordChunks = [];
let recordBytes = 0;
let recordedBlob = null;
let transcriptBusy = false;
const maxRecordBytes = 256 * 1024 * 1024;
const maxTranscriptWAV = 256 * 1024 * 1024;
const maxTranscriptSeconds = 7200;
let recordStarted = 0;
let currentCommunity = '';
let selection = 0;
let cursor = 0;
let polling = false;
let pmCall = null;
let incomingPM = null;
let roomJoined = false;
let roomCallID = '';
let roomMembers = [];
let calls = {};
let localStreams = {pm: null, room: null};
let muted = {pm: false, room: false};
let joinSent = {};
let audioContext = null;
let audioSequence = 0;
const pendingIceCap = 32;
const roomMaxMembers = 8;

function text(key, vars) {
  let value = T[key] || key;
  Object.keys(vars || {}).forEach(function (name) {
    value = value.split('{' + name + '}').join(vars[name]);
  });
  return value;
}
function applyTexts() {
  document.title = 'f2f — ' + (T.voice_title || 'f2f');
  document.querySelectorAll('[data-t]').forEach(function (el) {
    if (T[el.dataset.t] != null) el.textContent = T[el.dataset.t];
  });
}
function clearElement(el) {
  while (el.firstChild) el.removeChild(el.firstChild);
}
function shortID(id) {
  id = String(id || '');
  return id.length > 8 ? id.slice(0, 8) : id;
}
function peerName(id) {
  if (id === 'bot') return text('bot');
  if (!appState) return shortID(id);
  const profiles = (appState.profiles && appState.profiles[currentCommunity]) || {};
  if (profiles[id] && profiles[id].name) return profiles[id].name;
  const peers = (appState.peers && appState.peers[currentCommunity]) || [];
  for (let i = 0; i < peers.length; i++) {
    if (peers[i].peer_id === id && peers[i].name) return peers[i].name;
  }
  return shortID(id);
}
// imageSrc keeps only a data:image URL and drops quotes or angle brackets,
// so a stored picture cannot break out of the image element.
function imageSrc(url) {
  url = String(url || '');
  if (url.indexOf('data:image/') !== 0) return '';
  if (/["'<>]/.test(url)) return '';
  return url;
}
// avatarSrc returns the picture already known for this author in the open
// community: the local avatar, the bot drawing, or a received profile.
function avatarSrc(id) {
  if (!appState) return '';
  if (id === 'bot' || (appState.bot_peer && id === appState.bot_peer)) return imageSrc(appState.bot_avatar);
  if (id === appState.self) return imageSrc(appState.avatar);
  const profiles = (appState.profiles && appState.profiles[currentCommunity]) || {};
  return profiles[id] ? imageSrc(profiles[id].avatar) : '';
}
function initials(name) {
  name = String(name || '').replace(/\s+/g, ' ').trim();
  const parts = name.split(' ');
  const letters = parts.length > 1 ? parts[0].charAt(0) + parts[1].charAt(0) : name.slice(0, 2);
  return letters.toUpperCase();
}
function avatarHue(id) {
  let n = 0;
  id = String(id || '');
  for (let i = 0; i < id.length; i++) n = (n * 33 + id.charCodeAt(i)) >>> 0;
  return n % 360;
}
// avatarNode builds the chat portrait without HTML injection. A missing
// picture falls back to the same initials circle as the main interface.
function avatarNode(id, label) {
  const src = avatarSrc(id);
  if (src) {
    const picture = document.createElement('img');
    picture.className = 'avatar';
    picture.alt = '';
    picture.src = src;
    return picture;
  }
  const mark = document.createElement('span');
  mark.className = 'avatar';
  mark.setAttribute('aria-hidden', 'true');
  mark.style.background = 'hsl(' + avatarHue(id) + ' 55% 82%)';
  mark.textContent = initials(label);
  return mark;
}
function callKey(scope, callID, peer) {
  return scope + '|' + callID + '|' + peer;
}
function setStatus(message) {
  $('status').textContent = message || '';
}
function showError(err) {
  setStatus(text('voice_error', {error: String(err && err.message ? err.message : err)}));
}
async function requestJSON(url, options) {
  const response = await fetch(url, Object.assign({cache: 'no-store'}, options || {}));
  if (!response.ok) {
    const body = await response.text();
    throw new Error(body || response.statusText);
  }
  if (response.status === 204) return null;
  return response.json();
}
function getJSON(url) {
  return requestJSON(url);
}
function postJSON(url, body) {
  return requestJSON(url, {
    method: 'POST',
    headers: {'Content-Type': 'application/json'},
    body: JSON.stringify(body)
  });
}
function randomCallID() {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  return Array.from(bytes).map(function (b) { return b.toString(16).padStart(2, '0'); }).join('');
}
function getCall(scope, callID, peer, community) {
  const key = callKey(scope, callID, peer);
  if (!calls[key]) {
    calls[key] = {
      key: key, scope: scope, callID: callID, peer: peer, community: community,
      pc: null, pendingIce: [], active: false, incoming: false,
      makingOffer: false, offerSent: false, remoteReady: false, speaking: false,
      audio: null, source: null, analyser: null, analyserGain: null,
      speakingTimer: null
    };
  }
  return calls[key];
}
function linkLabel(call) {
  const state = call && call.pc ? call.pc.connectionState : 'new';
  if (state === 'connected') return text('voice_link_connected');
  if (state === 'connecting' || state === 'checking') return text('voice_link_connecting');
  if (state === 'failed' || state === 'disconnected') return text('voice_link_failed');
  if (state === 'closed') return text('voice_link_closed');
  return text('voice_link_new');
}
function roomIsSpeaking(peer) {
  const keys = Object.keys(calls);
  for (let i = 0; i < keys.length; i++) {
    const call = calls[keys[i]];
    if (call.peer === peer && call.speaking) return true;
  }
  return false;
}
function renderControls() {
  const peer = $('peer').value;
  const roomFull = roomMembers.length >= roomMaxMembers && !roomJoined;
  $('start-call').disabled = !currentCommunity || !peer || !!pmCall || !!incomingPM;
  $('accept-call').hidden = !incomingPM;
  $('reject-call').hidden = !incomingPM;
  $('hangup-call').hidden = !(pmCall || incomingPM);
  $('join-room').hidden = roomJoined;
  $('join-room').disabled = !currentCommunity || roomFull;
  $('leave-room').hidden = !roomJoined;
  $('mute-pm').textContent = text(muted.pm ? 'voice_unmute_pm' : 'voice_mute_pm');
  $('mute-room').textContent = text(muted.room ? 'voice_unmute_room' : 'voice_mute_room');
  $('community').disabled = !!pmCall || !!incomingPM || roomJoined;
  $('room-panel').hidden = false;
  $('incoming-banner').hidden = !incomingPM;
  if (incomingPM) {
    $('incoming-text').textContent = text('voice_incoming', {peer: peerName(incomingPM.peer)});
    $('pm-status').textContent = text('voice_incoming', {peer: peerName(incomingPM.peer)});
  } else if (pmCall) {
    $('pm-status').textContent = text('voice_calling', {peer: peerName(pmCall.peer)});
  } else {
    $('pm-status').textContent = text('voice_status_idle');
  }
  if (roomFull) {
    $('room-status').textContent = text('voice_room_full');
  } else {
    $('room-status').textContent = roomJoined ? text('voice_room_joined') : text('voice_status_idle');
  }
  $('room-count').textContent = text('voice_room_count', {count: String(roomMembers.length), max: String(roomMaxMembers)});
}
function renderSpeaking() {
  const list = $('speaking-list');
  clearElement(list);
  let any = false;
  Object.keys(calls).forEach(function (key) {
    const call = calls[key];
    if (!call.speaking) return;
    any = true;
    const item = document.createElement('li');
    item.className = 'speaking';
    item.textContent = peerName(call.peer) + ' — ' + text('voice_speaking');
    list.appendChild(item);
  });
  $('speaking-empty').hidden = any;
}
function renderRoom() {
  const list = $('room-members');
  clearElement(list);
  roomMembers.forEach(function (member) {
    const item = document.createElement('li');
    item.className = 'member' + (roomIsSpeaking(member.peer_id) ? ' speaking' : '');
    const name = document.createElement('span');
    const self = appState && member.peer_id === appState.self;
    name.textContent = self ? peerName(member.peer_id) + ' (' + text('voice_you') + ')' : peerName(member.peer_id);
    item.appendChild(name);
    if (!self) {
      const link = document.createElement('span');
      link.className = 'link';
      const call = roomCallID ? calls[callKey('room', roomCallID, member.peer_id)] : null;
      link.textContent = roomJoined ? linkLabel(call) : '';
      item.appendChild(link);
    }
    list.appendChild(item);
  });
  renderSpeaking();
}
function renderAll() {
  renderControls();
  renderRoom();
  renderChat();
  syncRecording();
  renderTranscript();
}
function chatMessages() {
  if (!appState || !currentCommunity) return [];
  if (chatScope === 'pm') {
    const peer = $('peer').value;
    if (!peer) return [];
    return ((appState.pm && appState.pm[peer]) || []).filter(function (message) {
      return (message.community_id || '') === currentCommunity;
    });
  }
  return ((appState.chat && appState.chat[currentCommunity]) || []).filter(function (message) {
    return !message.pm;
  });
}
function splitChatText(raw) {
  const value = String(raw || '');
  const start = value.indexOf('[[img:');
  const end = start >= 0 ? value.indexOf(']]', start) : -1;
  if (start < 0 || end < 0) return {prose: value, image: ''};
  const image = value.slice(start + 6, end);
  const allowed = image.indexOf('data:image/jpeg;base64,') === 0 || image.indexOf('data:image/png;base64,') === 0;
  return {
    prose: (value.slice(0, start) + value.slice(end + 2)).trim(),
    image: allowed ? image : ''
  };
}
function renderChat() {
  const log = $('chat-log');
  const messages = chatMessages();
  const signature = chatScope + '|' + currentCommunity + '|' + ($('peer').value || '') + '|' + ((appState && appState.profile_rev) || 0) + '|' + ((appState && appState.avatar) || '') + '|' + messages.map(function (message) {
    return [message.ts, message.from, message.text].join(':');
  }).join('\n');
  $('chat-pm').disabled = chatScope === 'pm';
  $('chat-room').disabled = chatScope === 'room';
  syncChatComposer();
  if (chatScope === 'pm' && !$('peer').value) {
    $('chat-status').textContent = text('voice_chat_pick_peer');
  } else if ($('chat-status').textContent === text('voice_chat_pick_peer')) {
    $('chat-status').textContent = '';
  }
  if (signature === chatSignature) return;
  const stick = log.scrollHeight - log.scrollTop - log.clientHeight < 32;
  chatSignature = signature;
  clearElement(log);
  if (!messages.length) {
    const empty = document.createElement('p');
    empty.className = 'meta';
    empty.textContent = text('voice_chat_empty');
    log.appendChild(empty);
  }
  messages.forEach(function (message) {
    const line = document.createElement('div');
    line.className = 'chat-line';
    const self = appState && message.from === appState.self;
    const label = self ? text('voice_you') : peerName(message.from);
    line.appendChild(avatarNode(message.from, label));
    const chatBody = document.createElement('div');
    chatBody.className = 'chat-body';
    const who = document.createElement('div');
    who.className = 'who';
    who.textContent = label;
    chatBody.appendChild(who);
    const parts = splitChatText(message.text);
    if (parts.prose) {
      const body = document.createElement('div');
      body.textContent = parts.prose;
      chatBody.appendChild(body);
    }
    if (parts.image) {
      const picture = document.createElement('img');
      picture.className = 'chat-pic';
      picture.src = parts.image;
      picture.alt = '';
      chatBody.appendChild(picture);
    }
    line.appendChild(chatBody);
    log.appendChild(line);
  });
  if (stick) log.scrollTop = log.scrollHeight;
}
// syncChatComposer locks private writing until a peer is chosen.
// Room chat stays writable, including while the private selector is empty.
function syncChatComposer() {
  const locked = chatScope === 'pm' && !$('peer').value;
  $('chat-text').disabled = locked;
  const send = $('chat-form').querySelector('button[type="submit"]');
  if (send) send.disabled = locked;
}
async function sendVoiceChat(event) {
  event.preventDefault();
  if (chatSending || !currentCommunity) return;
  const field = $('chat-text');
  const body = field.value.trim();
  if (!body) return;
  const payload = {community: currentCommunity, text: body};
  if (chatScope === 'pm') {
    const peer = $('peer').value;
    if (!peer) {
      $('chat-status').textContent = text('voice_chat_pick_peer');
      syncChatComposer();
      return;
    }
    payload.to = peer;
  }
  chatSending = true;
  try {
    await postJSON('/send', payload);
    if (field.value.trim() === body) field.value = '';
    $('chat-status').textContent = '';
    await loadState();
  } catch (err) {
    $('chat-status').textContent = String(err && err.message ? err.message : err);
  } finally {
    chatSending = false;
  }
}
function closeCall(call) {
  if (call.speakingTimer) clearInterval(call.speakingTimer);
  call.speakingTimer = null;
  if (call.source) {
    try { call.source.disconnect(); } catch (e) {}
    call.source = null;
  }
  if (call.analyserGain) {
    try { call.analyserGain.disconnect(); } catch (e) {}
    call.analyserGain = null;
  }
  if (call.pc) {
    call.pc.onicecandidate = null;
    call.pc.ontrack = null;
    call.pc.onconnectionstatechange = null;
    call.pc.close();
    call.pc = null;
  }
  if (call.audio) {
    call.audio.pause();
    call.audio.srcObject = null;
    call.audio.remove();
    call.audio = null;
  }
  call.active = false;
  call.remoteReady = false;
  call.speaking = false;
  call.pendingIce = [];
}
function stopStream(scope) {
  const stream = localStreams[scope];
  if (stream) stream.getTracks().forEach(function (track) { track.stop(); });
  localStreams[scope] = null;
}
function stopPMIfIdle() {
  if (!pmCall && !incomingPM) stopStream('pm');
}
function resetCalls(stopMedia) {
  Object.keys(calls).forEach(function (key) { closeCall(calls[key]); });
  calls = {};
  pmCall = null;
  incomingPM = null;
  roomJoined = false;
  roomCallID = '';
  joinSent = {};
  if (stopMedia) {
    stopStream('pm');
    stopStream('room');
  }
}
async function ensureLocalStream(scope) {
  if (localStreams[scope]) return localStreams[scope];
  if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) {
    throw new Error(text('voice_no_microphone'));
  }
  const stream = await navigator.mediaDevices.getUserMedia({audio: true, video: false});
  stream.getTracks().forEach(function (track) { track.enabled = !muted[scope]; });
  localStreams[scope] = stream;
  connectRecordingStream(stream);
  return stream;
}
async function sendForCall(call, type, payload) {
  if (call.community !== currentCommunity) return false;
  await postJSON('/voice/signals', {
    community_id: call.community,
    to: call.peer,
    scope: call.scope,
    call_id: call.callID,
    type: type,
    payload: payload || {}
  });
  return true;
}
function ensurePC(call) {
  if (call.pc) return call.pc;
  const pc = new RTCPeerConnection({iceServers: iceServers});
  call.pc = pc;
  pc.onicecandidate = function (event) {
    if (!event.candidate) return;
    sendForCall(call, 'ice', {candidate: event.candidate.toJSON()}).catch(showError);
  };
  pc.ontrack = function (event) {
    const stream = event.streams[0] || new MediaStream([event.track]);
    setupRemoteAudio(call, stream);
  };
  pc.onconnectionstatechange = function () {
    if (pc.connectionState === 'failed') setStatus(text('voice_connection_failed'));
    renderAll();
  };
  const stream = localStreams[call.scope];
  if (stream) stream.getTracks().forEach(function (track) { pc.addTrack(track, stream); });
  return pc;
}
async function makeOffer(call) {
  if (!call.pc || call.makingOffer || call.offerSent) return;
  call.makingOffer = true;
  try {
    const offer = await call.pc.createOffer();
    await call.pc.setLocalDescription(offer);
    const sent = await sendForCall(call, 'offer', {type: offer.type, sdp: offer.sdp});
    if (sent) {
      call.offerSent = true;
      call.active = true;
      renderAll();
    }
  } catch (err) {
    call.offerSent = false;
    showError(err);
  } finally {
    call.makingOffer = false;
  }
}
async function flushIce(call) {
  if (!call.pc || !call.remoteReady) return;
  const pending = call.pendingIce;
  call.pendingIce = [];
  for (let i = 0; i < pending.length; i++) {
    try {
      const candidate = pending[i] ? new RTCIceCandidate(pending[i]) : null;
      await call.pc.addIceCandidate(candidate);
    } catch (err) {
      pushPendingIce(call, pending[i]);
    }
  }
}
function setupRemoteAudio(call, stream) {
  if (call.audio) return;
  const audio = document.createElement('audio');
  audio.autoplay = true;
  audio.controls = true;
  audio.srcObject = stream;
  audio.dataset.peer = call.peer;
  audio.dataset.sequence = String(++audioSequence);
  $('audio-list').appendChild(audio);
  call.audio = audio;
  audio.play().catch(function () { setStatus(text('voice_audio_blocked')); });
  setupAnalyser(call, stream);
  connectRecordingStream(stream);
}
function setupAnalyser(call, stream) {
  const AudioContextClass = window.AudioContext || window.webkitAudioContext;
  if (!AudioContextClass) return;
  try {
    if (!audioContext) audioContext = new AudioContextClass();
    const source = audioContext.createMediaStreamSource(stream);
    const analyser = audioContext.createAnalyser();
    analyser.fftSize = 256;
    const silentGain = audioContext.createGain();
    silentGain.gain.value = 0;
    source.connect(analyser);
    analyser.connect(silentGain);
    silentGain.connect(audioContext.destination);
    call.source = source;
    call.analyser = analyser;
    call.analyserGain = silentGain;
    if (audioContext.state === 'suspended') audioContext.resume().catch(function () {});
    const data = new Uint8Array(analyser.fftSize);
    call.speakingTimer = setInterval(function () {
      analyser.getByteTimeDomainData(data);
      let sum = 0;
      for (let i = 0; i < data.length; i++) {
        const value = (data[i] - 128) / 128;
        sum += value * value;
      }
      const speaking = Math.sqrt(sum / data.length) > 0.015625;
      if (speaking !== call.speaking) {
        call.speaking = speaking;
        renderSpeaking();
      }
    }, 256);
  } catch (err) {
    // Audio analysis is an enhancement; playback still works without it.
  }
}
async function handleRoomJoin(call) {
  if (!call.active && roomCallCount() >= roomMaxMembers - 1) return;
  await ensureLocalStream('room');
  ensurePC(call);
  call.active = true;
  if (!joinSent[call.key]) {
    joinSent[call.key] = true;
    try {
      await sendForCall(call, 'join', {});
    } catch (err) {
      delete joinSent[call.key];
      throw err;
    }
  }
  if (appState.self < call.peer) await makeOffer(call);
  renderAll();
}
async function handleVoiceMessage(msg) {
  if (!msg || !appState || msg.community_id !== currentCommunity ||
      msg.to !== appState.self || msg.from === appState.self ||
      (msg.scope !== 'pm' && msg.scope !== 'room') || !msg.call_id || !msg.type) return;
  if (msg.scope === 'room' && !roomJoined && msg.type !== 'leave') return;
  const call = getCall(msg.scope, msg.call_id, msg.from, msg.community_id);
  // An incoming PM call is not active until acceptPM runs. Never let an
  // offer, answer, or ICE message bypass that consent and start media capture.
  if (msg.scope === 'pm' && (msg.type === 'offer' || msg.type === 'answer' || msg.type === 'ice') &&
      (pmCall !== call || !call.active)) return;
  switch (msg.type) {
    case 'call':
      if (msg.scope === 'pm' && !pmCall && !incomingPM) {
        incomingPM = call;
        call.incoming = true;
        renderAll();
      }
      break;
    case 'accept':
      if (msg.scope === 'pm' && pmCall === call) {
        call.active = true;
        await makeOffer(call);
        renderAll();
      }
      break;
    case 'reject':
    case 'cancel':
    case 'bye':
      if (pmCall === call) pmCall = null;
      if (incomingPM === call) incomingPM = null;
      closeCall(call);
      delete calls[call.key];
      stopPMIfIdle();
      renderAll();
      break;
    case 'offer':
      if (!msg.payload || typeof msg.payload.sdp !== 'string') break;
      await ensureLocalStream(call.scope);
      ensurePC(call);
      await call.pc.setRemoteDescription({type: 'offer', sdp: msg.payload.sdp});
      call.remoteReady = true;
      call.active = true;
      await flushIce(call);
      const answer = await call.pc.createAnswer();
      await call.pc.setLocalDescription(answer);
      await sendForCall(call, 'answer', {type: answer.type, sdp: answer.sdp});
      renderAll();
      break;
    case 'answer':
      if (call.pc && msg.payload && typeof msg.payload.sdp === 'string') {
        await call.pc.setRemoteDescription({type: 'answer', sdp: msg.payload.sdp});
        call.remoteReady = true;
        call.active = true;
        await flushIce(call);
        renderAll();
      }
      break;
    case 'ice':
      if (!msg.payload || !Object.prototype.hasOwnProperty.call(msg.payload, 'candidate')) break;
      if (call.pc && call.remoteReady) {
        try {
          const candidate = msg.payload.candidate ? new RTCIceCandidate(msg.payload.candidate) : null;
          await call.pc.addIceCandidate(candidate);
        } catch (err) {
          pushPendingIce(call, msg.payload.candidate);
        }
      } else {
        pushPendingIce(call, msg.payload.candidate);
      }
      break;
    case 'speaking':
      break;
    case 'join':
      if (msg.scope === 'room' && roomPeerAllowed(msg.from)) await handleRoomJoin(call);
      break;
    case 'leave':
      if (msg.scope === 'room') {
        closeCall(call);
        delete calls[call.key];
        delete joinSent[call.key];
        renderAll();
      }
      break;
  }
}
async function pollVoice(generation) {
  if (polling || !currentCommunity || generation !== selection) return;
  polling = true;
  try {
    const page = await getJSON('/voice/signals?community=' + encodeURIComponent(currentCommunity) + '&after=' + cursor);
    if (generation !== selection) return;
    if (page.reset) {
      resetCalls(true);
      roomMembers = [];
      cursor = page.revision;
      setStatus(text('voice_reset'));
      renderAll();
      return;
    }
    const messages = page.messages || [];
    for (let i = 0; i < messages.length; i++) {
      try {
        await handleVoiceMessage(messages[i].message);
      } catch (err) {
        showError(err);
      }
    }
    try {
      await loadRoom(generation);
    } catch (err) {}
    if (generation !== selection) return;
    cursor = page.revision;
    renderAll();
  } catch (err) {
    // Keep the cursor unchanged so a failed local poll can be retried.
  } finally {
    polling = false;
  }
}
// populatePeers fills the private-call selector. The empty first option keeps
// the browser from choosing the first peer before the user does.
function populatePeers() {
  const select = $('peer');
  const selected = select.value;
  clearElement(select);
  const placeholder = document.createElement('option');
  placeholder.value = '';
  placeholder.textContent = text('voice_peer_pick');
  select.appendChild(placeholder);
  if (!appState || !currentCommunity) return;
  const peers = (appState.peers && appState.peers[currentCommunity]) || [];
  peers.forEach(function (peer) {
    if (peer.peer_id === appState.self || peer.peer_id === 'bot') return;
    const option = document.createElement('option');
    option.value = peer.peer_id;
    option.textContent = peerName(peer.peer_id);
    select.appendChild(option);
  });
  select.value = selected;
  if (select.value !== selected) select.value = '';
}
// noteClientChange reloads the controller when the client process or the
// selected appearance changed. The first successful read only records them.
function noteClientChange(next) {
  if (!next) return false;
  if (next.ui_instance) {
    if (seenUIInstance && seenUIInstance !== next.ui_instance) {
      location.reload();
      return true;
    }
    seenUIInstance = next.ui_instance;
  }
  if (next.template_stamp) {
    if (seenTemplateStamp && seenTemplateStamp !== next.template_stamp) {
      location.reload();
      return true;
    }
    seenTemplateStamp = next.template_stamp;
  }
  return false;
}
// watchClient asks /state on the same 2-second rhythm as the main interface.
// A failed read during a restart is ignored; the next successful read reloads.
async function watchClient() {
  if (clientWatchBusy) return;
  clientWatchBusy = true;
  try {
    const next = await getJSON('/state');
    if (noteClientChange(next)) return;
    appState = next;
    renderChat();
  } catch (err) {
    // The local client may be restarting. Keep the current page until it answers.
  } finally {
    clientWatchBusy = false;
  }
}
async function loadState() {
  appState = await getJSON('/state');
  if (noteClientChange(appState)) return;
  const select = $('community');
  clearElement(select);
  (appState.communities || []).forEach(function (comm) {
    const option = document.createElement('option');
    option.value = comm.id;
    option.textContent = comm.name;
    select.appendChild(option);
  });
  if (!currentCommunity && appState.communities && appState.communities.length) {
    currentCommunity = appState.communities[0].id;
  }
  if (currentCommunity) select.value = currentCommunity;
  populatePeers();
  renderAll();
}
async function loadConfig() {
  const config = await getJSON('/voice/config');
  iceServers = config.voice_ice_servers || [];
  metadata = config.voice_room_metadata || 'hybrid';
  voiceTranscribe = !!config.voice_transcribe;
}
function pushPendingIce(call, candidate) {
  if (!call || call.pendingIce.length >= pendingIceCap) return;
  call.pendingIce.push(candidate);
}
function roomPeerAllowed(peer) {
  if (metadata !== 'server') return true;
  for (let i = 0; i < roomMembers.length; i++) {
    if (roomMembers[i].peer_id === peer) return true;
  }
  return false;
}
function roomCallCount() {
  let count = 0;
  Object.keys(calls).forEach(function (key) {
    const call = calls[key];
    if (call.scope === 'room' && (call.active || call.pc)) count++;
  });
  return count;
}
function communityPeerIDs() {
  const ids = [];
  if (!appState || !currentCommunity) return ids;
  const peers = (appState.peers && appState.peers[currentCommunity]) || [];
  peers.forEach(function (peer) {
    if (peer.peer_id && peer.peer_id !== appState.self && peer.peer_id !== 'bot') {
      ids.push(peer.peer_id);
    }
  });
  return ids;
}
async function loadRoom(generation) {
  if (!currentCommunity) return;
  const room = await getJSON('/voice/room?community=' + encodeURIComponent(currentCommunity));
  if (generation !== selection) return;
  roomCallID = room.call_id || '';
  roomMembers = room.members || [];
  renderRoom();
  if (roomJoined) announceRoomMembers();
}
function announceRoomMembers() {
  const seen = {};
  roomMembers.forEach(function (member) {
    if (appState && member.peer_id !== appState.self) {
      seen[member.peer_id] = true;
      sendRoomJoin(member.peer_id);
    }
  });
  // Client mode has no server roster, so the community peer list is the
  // discovery source. Hybrid keeps the roster as the announce hint and still
  // accepts an incoming join from a community peer missing from that snapshot.
  if (metadata === 'client') {
    communityPeerIDs().forEach(function (peer) {
      if (!seen[peer]) sendRoomJoin(peer);
    });
  }
}
async function selectCommunity() {
  const generation = ++selection;
  const previous = currentCommunity;
  const held = transcriptHeld;
  currentCommunity = $('community').value || '';
  transcriptLoadSent = false;
  transcriptHeld = false;
  transcriptCallSeen = false;
  cursor = 0;
  resetCalls(true);
  roomMembers = [];
  populatePeers();
  renderAll();
  if (held && previous) {
    postJSON('/voice/transcribe-release', {community_id: previous}).catch(function () {});
  }
  requestTranscriptLoad();
  if (!currentCommunity) {
    setStatus(text('voice_no_community'));
    return;
  }
  try {
    await loadConfig();
    if (generation !== selection) return;
    await loadRoom(generation);
    if (generation === selection) await pollVoice(generation);
  } catch (err) {
    if (generation === selection) showError(err);
  }
}
async function startPM() {
  const peer = $('peer').value;
  if (!peer || pmCall || incomingPM || !currentCommunity) return;
  let call = null;
  try {
    call = getCall('pm', randomCallID(), peer, currentCommunity);
    pmCall = call;
    chatScope = 'pm';
    chatSignature = '';
    await ensureLocalStream('pm');
    ensurePC(call);
    await sendForCall(call, 'call', {});
    renderAll();
  } catch (err) {
    pmCall = null;
    if (call) {
      closeCall(call);
      delete calls[call.key];
    }
    stopPMIfIdle();
    showError(err);
    renderAll();
  }
}
async function acceptPM() {
  const call = incomingPM;
  if (!call) return;
  incomingPM = null;
  pmCall = call;
  chatScope = 'pm';
  chatSignature = '';
  $('peer').value = call.peer;
  call.incoming = false;
  try {
    await ensureLocalStream('pm');
    ensurePC(call);
    call.active = true;
    await sendForCall(call, 'accept', {});
    renderAll();
  } catch (err) {
    pmCall = null;
    closeCall(call);
    delete calls[call.key];
    stopPMIfIdle();
    showError(err);
    renderAll();
  }
}
async function rejectPM() {
  const call = incomingPM;
  if (!call) return;
  incomingPM = null;
  try { await sendForCall(call, 'reject', {}); } catch (err) {}
  closeCall(call);
  delete calls[call.key];
  stopPMIfIdle();
  renderAll();
}
async function hangupPM() {
  const outgoing = pmCall;
  const incoming = incomingPM;
  pmCall = null;
  incomingPM = null;
  if (outgoing) {
    try { await sendForCall(outgoing, 'bye', {}); } catch (err) {}
    closeCall(outgoing);
    delete calls[outgoing.key];
  }
  if (incoming) {
    try { await sendForCall(incoming, 'reject', {}); } catch (err) {}
    closeCall(incoming);
    delete calls[incoming.key];
  }
  stopStream('pm');
  renderAll();
}
async function joinRoom() {
  if (roomJoined || !currentCommunity) return;
  if (roomMembers.length >= roomMaxMembers) {
    setStatus(text('voice_room_full'));
    return;
  }
  try {
    chatScope = 'room';
    chatSignature = '';
    await ensureLocalStream('room');
    const result = await postJSON('/voice/room', {community_id: currentCommunity, action: 'join'});
    roomCallID = result.call_id || roomCallID;
    roomJoined = true;
    joinSent = {};
    await loadRoom(selection);
    announceRoomMembers();
    renderAll();
  } catch (err) {
    if (!roomJoined) stopStream('room');
    showError(err);
  }
}
async function sendRoomJoin(peer) {
  if (!roomJoined || !roomCallID || !appState) return;
  if (roomCallCount() >= roomMaxMembers - 1 && !calls[callKey('room', roomCallID, peer)]) return;
  const call = getCall('room', roomCallID, peer, currentCommunity);
  if (joinSent[call.key]) return;
  joinSent[call.key] = true;
  try {
    await ensureLocalStream('room');
    ensurePC(call);
    await sendForCall(call, 'join', {});
    if (appState.self < peer) await makeOffer(call);
  } catch (err) {
    delete joinSent[call.key];
    showError(err);
  }
}
async function leaveRoom() {
  if (!roomJoined) return;
  const keys = Object.keys(calls);
  for (let i = 0; i < keys.length; i++) {
    const call = calls[keys[i]];
    if (call.scope !== 'room') continue;
    try { await sendForCall(call, 'leave', {}); } catch (err) {}
    closeCall(call);
    delete calls[call.key];
    delete joinSent[call.key];
  }
  try {
    await postJSON('/voice/room', {community_id: currentCommunity, action: 'leave'});
  } catch (err) {
    showError(err);
  }
  roomJoined = false;
  roomCallID = '';
  roomMembers = [];
  stopStream('room');
  renderAll();
}
// toggleFold hides or shows one side panel and keeps the button label in
// step with that state, so a collapsed card can be opened again.
function toggleFold(button) {
  const panel = document.getElementById(button.dataset.fold);
  if (!panel) return;
  const collapsed = panel.classList.toggle('collapsed');
  button.setAttribute('aria-expanded', collapsed ? 'false' : 'true');
  button.dataset.t = collapsed ? 'voice_unfold' : 'voice_fold';
  button.textContent = text(button.dataset.t);
}
// setDockHidden hides the call panels in the right column and leaves the
// discussion card visible. The toggle stays in the top bar so the other
// panels can be opened again.
function setDockHidden(hidden) {
  const shell = document.querySelector('.voice-shell');
  const button = $('dock-toggle');
  if (!shell || !button) return;
  shell.classList.toggle('dock-hidden', hidden);
  button.setAttribute('aria-expanded', hidden ? 'false' : 'true');
  button.dataset.t = hidden ? 'voice_show_dock' : 'voice_hide_dock';
  button.textContent = text(button.dataset.t);
  try { sessionStorage.setItem('f2f-voice-dock-hidden', hidden ? '1' : '0'); } catch (err) {}
}
// toggleDock flips the call panels between hidden and visible.
// The discussion card stays on screen either way.
function toggleDock() {
  const shell = document.querySelector('.voice-shell');
  setDockHidden(!(shell && shell.classList.contains('dock-hidden')));
}
// restoreDock applies the last hide choice kept for this tab.
function restoreDock() {
  let hidden = false;
  try { hidden = sessionStorage.getItem('f2f-voice-dock-hidden') === '1'; } catch (err) {}
  setDockHidden(hidden);
}
function toggleMute(scope) {
  muted[scope] = !muted[scope];
  const stream = localStreams[scope];
  if (stream) stream.getTracks().forEach(function (track) { track.enabled = !muted[scope]; });
  renderControls();
}
// translucentColor keeps the panel color chosen by the appearance and only
// lowers its opacity, so an uploaded theme still tints the side cards.
function translucentColor(raw, alpha) {
  const value = String(raw || '').trim();
  const match = value.match(/^rgba?\(\s*([\d.]+)[,\s]+([\d.]+)[,\s]+([\d.]+)(?:\s*[,/]\s*([\d.]+%?))?\s*\)$/i);
  if (!match) return '';
  const current = match[4] == null ? 1 : (String(match[4]).indexOf('%') >= 0 ? Number(match[4]) / 100 : Number(match[4]));
  if (!(current > 0)) return '';
  return 'rgba(' + match[1] + ', ' + match[2] + ', ' + match[3] + ', ' + alpha + ')';
}
// softenDockPanels lets a little of the theme show through the side panels
// and the window-share notice. It reads the color the appearance already
// painted, including an uploaded theme, and only lowers that opacity. A page
// rule must not replace the theme fill first: .voice-dock .float-panel would
// beat section.card. The notice sits above #share-videos, so this opacity
// does not cover a later shared window.
function softenDockPanels() {
  const alpha = 0.75;
  document.querySelectorAll('.voice-dock .float-panel, #share-empty').forEach(function (panel) {
    const next = translucentColor(getComputedStyle(panel).backgroundColor, alpha);
    if (next) panel.style.backgroundColor = next;
  });
}
// callIsActive reports whether this page is still in a private call or a room.
function callIsActive() {
  return !!(roomJoined || pmCall || (incomingPM && incomingPM.active));
}
// ensureRecordGraph creates the mixer that combines local and remote audio.
function ensureRecordGraph() {
  const AudioContextClass = window.AudioContext || window.webkitAudioContext;
  if (!AudioContextClass || !window.MediaRecorder) return false;
  if (!audioContext) audioContext = new AudioContextClass();
  if (!recordDest) {
    recordDest = audioContext.createMediaStreamDestination();
    recordMixer = audioContext.createGain();
    recordMixer.gain.value = 1;
    recordMixer.connect(recordDest);
  }
  return true;
}
// connectRecordingStream adds one call stream to the session recording.
function connectRecordingStream(stream) {
  if (!voiceTranscribe || !transcriptWanted || !stream || !ensureRecordGraph()) return;
  try {
    const source = audioContext.createMediaStreamSource(stream);
    source.connect(recordMixer);
  } catch (err) {}
}
// syncRecording starts a local recording while a call is active and keeps it
// in the browser when the call ends. Nothing is uploaded until the user asks.
function syncRecording() {
  if (!voiceTranscribe || !transcriptWanted) {
    stopRecording();
    transcriptCallSeen = false;
    requestTranscriptRelease();
    return;
  }
  if (callIsActive()) {
    transcriptCallSeen = true;
    requestTranscriptLoad();
    startRecording();
    return;
  }
  stopRecording();
  // A checked box before the call keeps the model loaded. The release waits
  // until a call that actually started has ended.
  if (transcriptCallSeen) {
    transcriptCallSeen = false;
    requestTranscriptRelease();
  }
}
// requestTranscriptLoad asks the local client to load the speech model.
// Recording does not wait for that load. A later transcription can still load it.
// While the call stays active, the same request is repeated every eight minutes
// so the server hold does not expire before the call ends.
function requestTranscriptLoad() {
  if (!voiceTranscribe || !transcriptWanted || !currentCommunity) return;
  if (transcriptLoadSent && Date.now() - transcriptLoadAt < transcriptRefreshMs) return;
  transcriptLoadSent = true;
  transcriptLoadAt = Date.now();
  const epoch = ++transcriptEpoch;
  postJSON('/voice/transcribe-load', {community_id: currentCommunity}).then(function () {
    if (epoch !== transcriptEpoch) return;
    transcriptHeld = true;
  }).catch(function () {
    if (epoch === transcriptEpoch) transcriptLoadSent = false;
  });
}
// requestTranscriptRelease tells the server that this call no longer needs the
// audio model. The server unloads it eight minutes later if no other call holds it.
function requestTranscriptRelease() {
  if ((!transcriptHeld && !transcriptLoadSent) || !currentCommunity) return;
  transcriptEpoch++;
  transcriptHeld = false;
  transcriptLoadSent = false;
  postJSON('/voice/transcribe-release', {community_id: currentCommunity}).catch(function () {});
}
// setTranscriptWanted follows the voice-page checkbox. Checking it starts the
// local recording when a call is active and asks the server to load the model.
function setTranscriptWanted(wanted) {
  transcriptWanted = !!wanted;
  if (!transcriptWanted) {
    transcriptLoadSent = false;
    stopRecording();
    recordedBlob = null;
    recordChunks = [];
    recordBytes = 0;
    transcriptCallSeen = false;
    requestTranscriptRelease();
  } else {
    requestTranscriptLoad();
  }
  syncRecording();
  renderTranscript();
}
// startRecording begins one MediaRecorder for the mixed call audio.
function startRecording() {
  if (mediaRecorder || !ensureRecordGraph()) return;
  recordedBlob = null;
  recordChunks = [];
  recordBytes = 0;
  let recorder;
  try {
    recorder = new MediaRecorder(recordDest.stream);
  } catch (err) {
    return;
  }
  mediaRecorder = recorder;
  recordStarted = Date.now();
  recorder.ondataavailable = function (event) {
    if (!event.data || !event.data.size) return;
    recordBytes += event.data.size;
    if (recordBytes > maxRecordBytes || (Date.now() - recordStarted) / 1000 > maxTranscriptSeconds) {
      stopRecording();
      setStatus(text('voice_transcript_too_long'));
      return;
    }
    recordChunks.push(event.data);
  };
  recorder.onstop = function () {
    if (transcriptWanted && recordChunks.length) recordedBlob = new Blob(recordChunks, {type: recorder.mimeType || 'audio/webm'});
    mediaRecorder = null;
    renderTranscript();
  };
  recorder.start(1000);
  if (localStreams.pm) connectRecordingStream(localStreams.pm);
  if (localStreams.room) connectRecordingStream(localStreams.room);
  Object.keys(calls).forEach(function (key) {
    const call = calls[key];
    if (call && call.audio && call.audio.srcObject) connectRecordingStream(call.audio.srcObject);
  });
}
// stopRecording ends the current recorder and keeps the captured audio.
function stopRecording() {
  if (!mediaRecorder || mediaRecorder.state === 'inactive') return;
  try { mediaRecorder.stop(); } catch (err) { mediaRecorder = null; }
}
// renderTranscript shows the download button only after a call left a recording
// and the server accepts transcription.
function renderTranscript() {
  const panel = $('transcript-panel');
  const button = $('download-transcript');
  const status = $('transcript-status');
  if (!panel || !button || !status) return;
  panel.hidden = !voiceTranscribe;
  button.hidden = !recordedBlob || !!mediaRecorder || transcriptBusy;
  if (transcriptBusy) status.textContent = text('voice_transcript_working');
  else if (mediaRecorder) status.textContent = text('voice_transcript_recording');
  else if (recordedBlob) status.textContent = text('voice_transcript_ready');
  else status.textContent = '';
}
// downloadTranscript converts the local recording to WAV, asks the server for
// the text, and saves that text as a file. The live call audio is not sent.
async function downloadTranscript() {
  if (!recordedBlob || !currentCommunity || transcriptBusy) return;
  transcriptBusy = true;
  renderTranscript();
  try {
    const wav = await recordingToWav(recordedBlob);
    if (wav.byteLength > maxTranscriptWAV) throw new Error(text('voice_transcript_too_long'));
    const response = await fetch('/voice/transcribe?community_id=' + encodeURIComponent(currentCommunity), {
      method: 'POST',
      headers: {'Content-Type': 'audio/wav'},
      body: wav,
      cache: 'no-store'
    });
    if (!response.ok) throw new Error((await response.text()) || response.statusText);
    const result = await response.json();
    const blob = new Blob([result.text || ''], {type: 'text/plain;charset=utf-8'});
    const link = document.createElement('a');
    link.href = URL.createObjectURL(blob);
    link.download = 'f2f-transcription.txt';
    link.click();
    URL.revokeObjectURL(link.href);
    $('transcript-status').textContent = text('voice_transcript_saved');
  } catch (err) {
    showError(err);
  } finally {
    transcriptBusy = false;
    renderTranscript();
  }
}
// recordingToWav decodes the browser recording and writes 16 kHz mono PCM.
async function recordingToWav(blob) {
  const AudioContextClass = window.AudioContext || window.webkitAudioContext;
  const raw = await blob.arrayBuffer();
  const decoder = new AudioContextClass();
  const decoded = await decoder.decodeAudioData(raw.slice(0));
  if (decoder.close) decoder.close();
  if (decoded.duration > maxTranscriptSeconds) throw new Error(text('voice_transcript_too_long'));
  const rate = 16000;
  const frames = Math.max(1, Math.ceil(decoded.duration * rate));
  const offline = new OfflineAudioContext(1, frames, rate);
  const source = offline.createBufferSource();
  source.buffer = decoded;
  source.connect(offline.destination);
  source.start();
  const rendered = await offline.startRendering();
  return encodeWav(rendered.getChannelData(0), rate);
}
// encodeWav writes a 16-bit mono PCM WAV from float samples.
function encodeWav(samples, rate) {
  const buffer = new ArrayBuffer(44 + samples.length * 2);
  const view = new DataView(buffer);
  writeAscii(view, 0, 'RIFF');
  view.setUint32(4, 36 + samples.length * 2, true);
  writeAscii(view, 8, 'WAVE');
  writeAscii(view, 12, 'fmt ');
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true);
  view.setUint16(22, 1, true);
  view.setUint32(24, rate, true);
  view.setUint32(28, rate * 2, true);
  view.setUint16(32, 2, true);
  view.setUint16(34, 16, true);
  writeAscii(view, 36, 'data');
  view.setUint32(40, samples.length * 2, true);
  let offset = 44;
  for (let i = 0; i < samples.length; i++, offset += 2) {
    let sample = Math.max(-1, Math.min(1, samples[i]));
    view.setInt16(offset, sample < 0 ? sample * 0x8000 : sample * 0x7fff, true);
  }
  return buffer;
}
// writeAscii stores a four-character WAV tag.
function writeAscii(view, offset, textValue) {
  for (let i = 0; i < textValue.length; i++) view.setUint8(offset + i, textValue.charCodeAt(i));
}
async function initVoicePage() {
  applyTexts();
  softenDockPanels();
  restoreDock();
  $('dock-toggle').addEventListener('click', toggleDock);
  document.querySelectorAll('button.fold').forEach(function (button) {
    button.addEventListener('click', function () { toggleFold(button); });
  });
  $('community').addEventListener('change', selectCommunity);
  $('peer').addEventListener('change', function () {
    renderControls();
    renderChat();
  });
  $('chat-pm').addEventListener('click', function () {
    chatScope = 'pm';
    chatSignature = '';
    renderChat();
  });
  $('chat-room').addEventListener('click', function () {
    chatScope = 'room';
    chatSignature = '';
    renderChat();
  });
  $('chat-form').addEventListener('submit', sendVoiceChat);
  $('start-call').addEventListener('click', startPM);
  $('accept-call').addEventListener('click', acceptPM);
  $('reject-call').addEventListener('click', rejectPM);
  $('accept-call-banner').addEventListener('click', acceptPM);
  $('reject-call-banner').addEventListener('click', rejectPM);
  $('hangup-call').addEventListener('click', hangupPM);
  $('join-room').addEventListener('click', joinRoom);
  $('leave-room').addEventListener('click', leaveRoom);
  $('mute-pm').addEventListener('click', function () { toggleMute('pm'); });
  $('mute-room').addEventListener('click', function () { toggleMute('room'); });
  $('download-transcript').addEventListener('click', downloadTranscript);
  $('transcript-enable').addEventListener('change', function () {
    setTranscriptWanted(this.checked);
  });
  try {
    await Promise.all([loadState(), loadConfig()]);
    await selectCommunity();
  } catch (err) {
    showError(err);
  }
  setInterval(function () { pollVoice(selection); }, 1000);
  setInterval(watchClient, 2000);
  setInterval(function () {
    loadState().catch(function () {});
  }, 8000);
}
initVoicePage();
`
