package main

// voicePageJS is the browser-side WebRTC state machine. It uses only native
// browser APIs and the authenticated local voice routes.
const voicePageJS = `const T = __TEXTS__;
const $ = function (id) { return document.getElementById(id); };
let appState = null;
let iceServers = [];
let metadata = 'hybrid';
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
  if (!appState) return shortID(id);
  const profiles = (appState.profiles && appState.profiles[currentCommunity]) || {};
  if (profiles[id] && profiles[id].name) return profiles[id].name;
  const peers = (appState.peers && appState.peers[currentCommunity]) || [];
  for (let i = 0; i < peers.length; i++) {
    if (peers[i].peer_id === id && peers[i].name) return peers[i].name;
  }
  return shortID(id);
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
function renderControls() {
  const peer = $('peer').value;
  $('start-call').disabled = !currentCommunity || !peer || !!pmCall || !!incomingPM;
  $('accept-call').hidden = !incomingPM;
  $('reject-call').hidden = !incomingPM;
  $('hangup-call').hidden = !(pmCall || incomingPM);
  $('join-room').hidden = roomJoined;
  $('leave-room').hidden = !roomJoined;
  $('mute-pm').textContent = text(muted.pm ? 'voice_unmute_pm' : 'voice_mute_pm');
  $('mute-room').textContent = text(muted.room ? 'voice_unmute_room' : 'voice_mute_room');
  $('community').disabled = !!pmCall || !!incomingPM || roomJoined;
  $('room-panel').hidden = metadata === 'client';
  if (incomingPM) {
    $('pm-status').textContent = text('voice_incoming', {peer: peerName(incomingPM.peer)});
  } else if (pmCall) {
    $('pm-status').textContent = text('voice_calling', {peer: peerName(pmCall.peer)});
  } else {
    $('pm-status').textContent = text('voice_status_idle');
  }
  $('room-status').textContent = roomJoined ? text('voice_room_joined') : text('voice_status_idle');
}
function renderSpeaking() {
  const list = $('speaking-list');
  clearElement(list);
  Object.keys(calls).forEach(function (key) {
    const call = calls[key];
    if (!call.speaking) return;
    const item = document.createElement('li');
    item.className = 'speaking';
    item.textContent = peerName(call.peer) + ' — ' + text('voice_speaking');
    list.appendChild(item);
  });
}
function renderRoom() {
  const list = $('room-members');
  clearElement(list);
  roomMembers.forEach(function (member) {
    if (!appState || member.peer_id === appState.self) return;
    const item = document.createElement('li');
    item.textContent = peerName(member.peer_id);
    list.appendChild(item);
  });
  renderSpeaking();
}
function renderAll() {
  renderControls();
  renderRoom();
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
      call.pendingIce.push(pending[i]);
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
          call.pendingIce.push(msg.payload.candidate);
        }
      } else {
        call.pendingIce.push(msg.payload.candidate);
      }
      break;
    case 'speaking':
      call.speaking = !!(msg.payload && msg.payload.speaking);
      renderSpeaking();
      break;
    case 'join':
      if (msg.scope === 'room') await handleRoomJoin(call);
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
    if (metadata !== 'client') {
      try {
        await loadRoom(generation);
      } catch (err) {}
    }
    if (generation !== selection) return;
    cursor = page.revision;
    renderAll();
  } catch (err) {
    // Keep the cursor unchanged so a failed local poll can be retried.
  } finally {
    polling = false;
  }
}
function populatePeers() {
  const select = $('peer');
  clearElement(select);
  if (!appState || !currentCommunity) return;
  const peers = (appState.peers && appState.peers[currentCommunity]) || [];
  peers.forEach(function (peer) {
    if (peer.peer_id === appState.self || peer.peer_id === 'bot') return;
    const option = document.createElement('option');
    option.value = peer.peer_id;
    option.textContent = peerName(peer.peer_id);
    select.appendChild(option);
  });
}
async function loadState() {
  appState = await getJSON('/state');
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
    select.value = currentCommunity;
  }
  populatePeers();
  renderAll();
}
async function loadConfig() {
  const config = await getJSON('/voice/config');
  iceServers = config.voice_ice_servers || [];
  metadata = config.voice_room_metadata || 'hybrid';
}
async function loadRoom(generation) {
  if (!currentCommunity || metadata === 'client') return;
  const room = await getJSON('/voice/room?community=' + encodeURIComponent(currentCommunity));
  if (generation !== selection) return;
  roomCallID = room.call_id || '';
  roomMembers = room.members || [];
  renderRoom();
  if (roomJoined) announceRoomMembers();
}
function announceRoomMembers() {
  roomMembers.forEach(function (member) {
    if (appState && member.peer_id !== appState.self) sendRoomJoin(member.peer_id);
  });
}
async function selectCommunity() {
  const generation = ++selection;
  currentCommunity = $('community').value || '';
  cursor = 0;
  resetCalls(true);
  roomMembers = [];
  populatePeers();
  renderAll();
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
  try {
    await ensureLocalStream('room');
    const result = await postJSON('/voice/room', {community_id: currentCommunity, action: 'join'});
    roomCallID = result.call_id || roomCallID;
    roomJoined = true;
    joinSent = {};
    await loadRoom(selection);
    renderAll();
  } catch (err) {
    if (!roomJoined) stopStream('room');
    showError(err);
  }
}
async function sendRoomJoin(peer) {
  if (!roomJoined || !roomCallID || !appState) return;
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
function toggleMute(scope) {
  muted[scope] = !muted[scope];
  const stream = localStreams[scope];
  if (stream) stream.getTracks().forEach(function (track) { track.enabled = !muted[scope]; });
  renderControls();
}
async function initVoicePage() {
  applyTexts();
  $('community').addEventListener('change', selectCommunity);
  $('peer').addEventListener('change', renderControls);
  $('start-call').addEventListener('click', startPM);
  $('accept-call').addEventListener('click', acceptPM);
  $('reject-call').addEventListener('click', rejectPM);
  $('hangup-call').addEventListener('click', hangupPM);
  $('join-room').addEventListener('click', joinRoom);
  $('leave-room').addEventListener('click', leaveRoom);
  $('mute-pm').addEventListener('click', function () { toggleMute('pm'); });
  $('mute-room').addEventListener('click', function () { toggleMute('room'); });
  try {
    await Promise.all([loadState(), loadConfig()]);
    await selectCommunity();
  } catch (err) {
    showError(err);
  }
  setInterval(function () { pollVoice(selection); }, 1000);
}
initVoicePage();
`
