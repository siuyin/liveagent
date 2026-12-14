let ws = null;
let audioCtx = null;
let micStream = null;
let nextPlayTime = 0;
let pendingText = '';

// sessionWanted tracks user intent to have a session: it stays true
// across connect retries and is cleared only by stopSession. Retry
// delays (ms) back off across attempts so a transient handshake
// rejection — e.g. a 429 from the hosting platform's edge rate limiter
// when the page-load burst lands together with the WebSocket upgrade —
// gets several spaced chances before the session is declared failed.
let sessionWanted = false;
let connectAttempts = 0;
let retryTimer = null;
const CONNECT_RETRY_DELAYS_MS = [1500, 3000, 6000, 12000];

// Sent on every new session so the model responds first. The fake script
// in main.go recognizes the same string (introPrompt) and greets back.
const INTRO_PROMPT = 'Briefly introduce yourself';

// One id per browser tab: the server keeps a separate transcript per id,
// so tabs and devices never see each other's sessions. sessionStorage
// keeps the id across reloads within the tab; where storage is
// unavailable the id is simply regenerated per load.
function clientID() {
  try {
    const existing = sessionStorage.getItem('liveagent-client-id');
    if (existing) return existing;

    const id = newID();
    sessionStorage.setItem('liveagent-client-id', id);
    return id;
  } catch {
    return newID();
  }
}

// crypto.randomUUID is only available in secure contexts (https or
// localhost), so phones opening the page over plain http://192.168.x.x
// need a fallback built from getRandomValues, which works everywhere.
function newID() {
  if (typeof crypto.randomUUID === 'function') return crypto.randomUUID();

  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  bytes[6] = (bytes[6] & 0x0f) | 0x40;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = [...bytes].map(b => b.toString(16).padStart(2, '0'));
  return `${hex.slice(0, 4).join('')}-${hex.slice(4, 6).join('')}-${hex.slice(6, 8).join('')}-${hex.slice(8, 10).join('')}-${hex.slice(10).join('')}`;
}

const CLIENT_ID = clientID();

// Route this tab's SSE stream to its own transcript namespace. This
// classic script runs at parse time, before Datastar's deferred module
// boots and reads data-init.
document.body.setAttribute('data-init', `@get('events?client=${CLIENT_ID}')`);

function setSignals(micActive, statusText) {
  document.body.dataset.signals = JSON.stringify({ micActive, statusText });
}

// Keep the transcript window pinned to its newest line. Observing
// document.body (not the window) is required because Datastar patches
// replace the #transcript-view subtree, detaching direct observers.
// characterData is essential: consecutive same-role segments coalesce
// into one entry, so streaming updates morph text inside the existing
// entry rather than adding child nodes.
function scrollTranscriptToBottom() {
  const el = document.getElementById('transcript-scroll');
  if (!el) return;
  el.scrollTop = el.scrollHeight;
}
new MutationObserver(scrollTranscriptToBottom).observe(document.body, { childList: true, characterData: true, subtree: true });

// sendTextFrame sends one {"text": ...} frame on the session WebSocket.
function sendTextFrame(text) {
  ws.send(JSON.stringify({ text }));
}

function stopMic() {
  if (!micStream) return;
  micStream.getTracks().forEach(t => t.stop());
  micStream = null;
}

// pageDir returns the directory portion of the page URL (e.g. "/" when
// served at the root, "/ai/" behind a reverse proxy that mounts the app
// under a prefix). All app URLs are built from it so the page works under
// any mount prefix; the proxy strips the prefix before forwarding.
function pageDir() {
  return location.pathname.slice(0, location.pathname.lastIndexOf('/') + 1);
}

async function stopSession(statusText) {
  sessionWanted = false;
  connectAttempts = 0;
  if (retryTimer) {
    clearTimeout(retryTimer);
    retryTimer = null;
  }
  // The transcript is intentionally retained when the session ends
  // (manual stop, disconnect, or idle timeout) so it can still be read
  // afterwards; starting the next session clears it (see openSession).
  if (ws) {
    const closing = ws;
    ws = null;
    closing.close();
  }
  stopMic();
  if (audioCtx) {
    await audioCtx.close();
    audioCtx = null;
  }
  setSignals(false, statusText);
}

let lastToggleAt = 0;

async function toggleVoice() {
  // Some mobile browsers/webviews deliver a tap as two events; a second
  // toggle within moments would end the session that was just started.
  const now = Date.now();
  if (now - lastToggleAt < 800) return;
  lastToggleAt = now;

  if (ws || sessionWanted) {
    await stopSession('Session ended');
    return;
  }
  openSession(true);
}

// openSession starts a new session: it clears this tab's retained
// transcript from the previous session, then connects the WebSocket to
// /ws. With withMic it also starts microphone capture (16 kHz PCM16 via
// the pcm-processor worklet); without it the session is text-only. A
// denied mic falls back to text-only rather than failing the session. A
// handshake failure before the socket opens is retried with backoff (see
// CONNECT_RETRY_DELAYS_MS) within the same session attempt — the clear
// runs once here, not per retry — and a failure after a successful open
// ends the session. Callers do not await openSession; the clear still
// completes before the socket connects (and thus before any typed text
// is recorded on open).
async function openSession(withMic) {
  sessionWanted = true;
  connectAttempts = 0;
  if (retryTimer) {
    clearTimeout(retryTimer);
    retryTimer = null;
  }
  await fetch(`${pageDir()}transcript/clear?client=${CLIENT_ID}`, { method: 'POST', keepalive: true }).catch(() => {});
  attemptConnect(withMic);
}

function attemptConnect(withMic) {
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
  ws = new WebSocket(`${proto}//${location.host}${pageDir()}ws?client=${CLIENT_ID}`);
  const myWs = ws;
  ws.binaryType = 'arraybuffer';
  let opened = false;
  setSignals(false, 'Connecting…');

  ws.onopen = async () => {
    opened = true;
    connectAttempts = 0;
    setSignals(false, 'Listening…');
    sendTextFrame(INTRO_PROMPT);
    if (pendingText) {
      const text = pendingText;
      pendingText = '';
      await sendTypedText(text);
    }
    if (withMic) await startMicCapture();
  };

  ws.onmessage = async (event) => {
    // Text frames carry transcriptions or idle-timeout countdowns, but
    // this page renders transcripts server-side over SSE; only binary
    // model audio is handled here. The bridge sends an idle_timeout
    // frame every 5 seconds with the time left before it closes the
    // session — surface it in the console for debugging.
    if (typeof event.data === 'string') {
      try {
        const msg = JSON.parse(event.data);
        if (typeof localStorage !== 'undefined' && localStorage.getItem('LIVEAGENT_DEBUG_TRANSCRIPTION') === '1') {
          console.log('[liveagent] ws transcription:', msg);
        }
        if (msg.type === 'idle_timeout') {
          console.log(`[liveagent] session closes in ${Math.ceil(msg.remaining_sec)}s (idle timeout)`);
        }
      } catch {
        // Not JSON — ignore.
      }
      return;
    }
    playPCM(event.data);
  };

  ws.onclose = () => {
    if (ws === myWs) ws = null;
    if (!opened && sessionWanted && connectAttempts < CONNECT_RETRY_DELAYS_MS.length) {
      const delay = CONNECT_RETRY_DELAYS_MS[connectAttempts];
      connectAttempts++;
      retryTimer = setTimeout(() => {
        retryTimer = null;
        if (sessionWanted) attemptConnect(withMic);
      }, delay);
      return;
    }
    if (sessionWanted) stopSession(opened ? 'Session ended' : 'Connection failed');
  };
}

// startMicCapture opens the microphone at 16 kHz and forwards worklet
// PCM16 frames to the session. On failure it leaves the session text-only.
async function startMicCapture() {
  try {
    audioCtx = new AudioContext({ sampleRate: 16000 });
    await audioCtx.audioWorklet.addModule(`${pageDir()}pcm-processor.js`);
    micStream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, sampleRate: 16000, noiseSuppression: true, echoCancellation: true } });
    const src = audioCtx.createMediaStreamSource(micStream);
    const worklet = new AudioWorkletNode(audioCtx, 'pcm-processor');
    worklet.port.onmessage = (e) => {
      if (ws && ws.readyState === WebSocket.OPEN) ws.send(e.data);
    };
    src.connect(worklet);
    nextPlayTime = audioCtx.currentTime;
    setSignals(true, 'Microphone active');
  } catch (err) {
    console.error('microphone unavailable, continuing text-only:', err);
    setSignals(false, 'Mic unavailable — type below');
  }
}

// pcm16ToFloat32 converts a PCM16 mono ArrayBuffer to Float32 samples.
function pcm16ToFloat32(data) {
  const pcm16 = new Int16Array(data);
  const float32 = new Float32Array(pcm16.length);
  for (let i = 0; i < pcm16.length; i++) float32[i] = pcm16[i] / 32768.0;
  return float32;
}

// Model audio is 24kHz PCM16 mono; schedule chunks back-to-back.
function playPCM(data) {
  const playCtx = audioCtx || new AudioContext({ sampleRate: 24000 });
  if (playCtx.state === 'suspended') playCtx.resume();
  const float32 = pcm16ToFloat32(data);
  const buf = playCtx.createBuffer(1, float32.length, 24000);
  buf.copyToChannel(float32, 0);
  const src = playCtx.createBufferSource();
  src.buffer = buf;
  src.connect(playCtx.destination);
  const startAt = Math.max(playCtx.currentTime, nextPlayTime);
  src.start(startAt);
  nextPlayTime = startAt + buf.duration;
}

// recordTypedText stores one typed message in this tab's transcript
// server-side (see userTextHandler in main.go): the Live API transcribes
// audio input but never echoes text turns back, so without this typed
// messages would be missing under "You". Failures are ignored — the
// message still goes to the session either way.
async function recordTypedText(text) {
  try {
    await fetch(`${pageDir()}transcript/user?client=${CLIENT_ID}`, { method: 'POST', body: text });
  } catch {
    // Best effort only.
  }
}

// sendTypedText records the message under "You" first, then sends it, so
// its transcript entry always precedes the model's reply. The internal
// intro prompt bypasses this and is sent raw via sendTextFrame.
async function sendTypedText(text) {
  await recordTypedText(text);
  sendTextFrame(text);
}

function sendText(el) {
  const text = el.value.trim();
  if (!text) return;
  el.value = '';
  if (ws && ws.readyState === WebSocket.OPEN) {
    void sendTypedText(text);
    return;
  }
  // No open session yet: queue the text; onopen records and sends it once
  // the connection is up (opening a text-only session if needed).
  pendingText = text;
  if (!ws && !sessionWanted) openSession(false);
}
