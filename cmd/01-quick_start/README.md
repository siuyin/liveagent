# cmd/01-quick_start — LiveAgent browser voice app

A runnable end-to-end example for the [`liveagent`](../../README.md) library: a web page
that holds a Gemini Live voice session in the browser. It captures microphone audio
(16 kHz PCM16 via an AudioWorklet), streams it to the Live API through the library's
`ws` bridge, plays model audio (24 kHz PCM16) back, and renders the transcript live
over Server-Sent Events (Datastar). The assistant's one tool is `tavily_search`,
backed by the [Tavily](https://tavily.com) API for current/factual questions
(weather, news, …).

## Run it (real API)

From the repository root:

```bash
GEMINI_API_KEY=... TAVILY_API_KEY=... go run ./cmd/01-quick_start
# then open http://localhost:8080 and allow microphone access
```

Both keys are required; startup fails fast naming the missing one. To build a
binary instead: `go build -o quick-start ./cmd/01-quick_start`.

Browsers only expose the microphone in a **secure context** — `http://localhost`
counts; a LAN IP over plain HTTP does not (use HTTPS, e.g. behind the proxy below,
or tunnel). If microphone access is denied, the session falls back to text-only
(the badge reads “Mic unavailable — type below”).

## Run it offline (fake session, no keys)

```bash
LIVEAGENT_FAKE_LIVE=1 go run ./cmd/01-quick_start
# then open http://localhost:8080
```

Fully offline against the scripted fake session (`fake.Script`):

- on connect, the page sends an intro prompt and the fake greets back;
- typed text is echoed back (`echo: …`) and recorded under **You**;
- typing `search weather in New York` (or `ping`) runs the `tavily_search` tool
  flow against a canned stub handler (“Stub answer for: …”);
- transcripts only — the fake emits no audio, and captured microphone audio is
  ignored.

## Environment variables

| Variable | Required | Purpose |
|----------|----------|---------|
| `GEMINI_API_KEY` | real mode | Gemini Live API key |
| `TAVILY_API_KEY` | real mode | Tavily search API key |
| `TAVILY_BASE_URL` | no | Overrides the Tavily endpoint (default `https://api.tavily.com/search`); used by tests against stubs |
| `LIVEAGENT_FAKE_LIVE` | no | Set to `1` for the offline fake session (neither key needed) |
| `LIVEAGENT_LIVE_MODEL` | no | Overrides the Live model (default `gemini-4-live`) |
| `LIVEAGENT_LIVE_VOICE` | no | Overrides the voice (default `Elio`) |
| `LIVEAGENT_IDLE_TIMEOUT` | no | Closes the voice session after this long without user activity — a Go duration such as `30s` or `2m` (default `2m`); `0` disables |
| `PORT` | no | Listen port (default `8080`) |

The startup log line reports the mode: `[quick-start] listening on :8080 (Using Live API)`
or `(Using Fake API)`.

## How it works

| Route | Purpose |
|-------|---------|
| `/` | Embedded page and static assets (`web/`), served `Cache-Control: no-cache` |
| `/ws?client=<id>` | WebSocket bridge (library `ws` package): one Live session per connection; binary PCM audio in/out, `{"text": …}` turns in, transcription frames out |
| `/events?client=<id>` | Datastar SSE: the client's transcript fragment, patched on every transcription; `:` keepalive comments every 30 s for proxy read timeouts |
| `POST /transcript/user?client=<id>` | Records one typed message (raw text body) as a “You” entry — the Live API transcribes audio input but never echoes text turns back; the page posts before sending so ordering is preserved |
| `POST /transcript/clear?client=<id>` | Empties the client's transcript (sent when a new session starts; the previous session's transcript is retained when it ends, for reading after manual stop, disconnect, or idle timeout) |

Transcript rendering is server-side: sessions' transcriptions land in a per-client
`history` (interim/final coalescing: consecutive same-role segments merge into one
entry), which is re-rendered as an HTML fragment and patched into the page over SSE.
Entries are chat bubbles — yours right/blue, the assistant's left/green — and the
page autoscrolls (a `MutationObserver` watches `characterData` too, since coalesced
updates morph existing entries in place).

**Status badge:** the page's `statusText` signal is owned by the client: “Ready to
talk” (idle, blue), “Microphone active” (capturing, red), “Mic unavailable — type
below” (denied; text-only), “Session ended” / “Connection failed” after stop.

**Per-tab isolation:** each browser tab generates a UUID in `sessionStorage` and
sends it as `?client=` on `/ws`, `/events`, and both `/transcript/*` endpoints.
The server keeps one transcript state per id (`clientSessions`), so tabs and
devices never see each other's transcripts, and stopping a session clears only
its own tab. Requests without a client id are rejected with `400`. States with
no SSE subscriber are swept after 5 idle minutes. (The id survives reloads
within the tab; where `sessionStorage` is unavailable it is regenerated per load.
IDs are minted with `crypto.randomUUID()` where available and a
`crypto.getRandomValues()` fallback elsewhere — `randomUUID` exists only in
secure contexts.)

### Files

| File | Contents |
|------|----------|
| `main.go` | HTTP mux (`buildMux`, the testable seam), session config/tool wiring, fake script, per-client `history`/`broadcaster`/`clientSessions`, SSE handler, transcript fragment template |
| `tavily.go` | Tavily search client + tool handler + canned fake stub |
| `web/index.html` | Page: Datastar signals (`micActive`, `statusText`), transcript target `#transcript-view` |
| `web/app.js` | Session lifecycle: WebSocket, mic capture/playback wiring, per-tab client id, typed-text recording, scroll pinning |
| `web/pcm-processor.js` | AudioWorklet: mic → 16 kHz PCM16 frames |
| `web/pcm-convert.js` | PCM16 ↔ Float32 conversion (node-tested) |
| `web/style.css` | Open Props styling: bubbles, badge states |

## Behind a reverse proxy (path prefix)

All page URLs (assets, `/events`, `/ws`, `/transcript/*`, the worklet) are built
relative to the page's own path, so the app works mounted under any prefix as long
as the proxy strips the prefix before forwarding — e.g. nginx with a trailing
slash on `proxy_pass`:

```nginx
location /ai/ {
    proxy_pass http://192.168.1.122:8080/;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_read_timeout 120s;
    proxy_buffering off;
}
```

Then open `https://your-host/ai/` — the trailing slash matters (relative URLs
resolve against it). `proxy_buffering off` keeps SSE and the WebSocket
unbuffered. Serve it over HTTPS: microphone capture requires a secure context.

**CDN caching gotcha:** the origin sends `Cache-Control: no-cache`, but a CDN in
front (e.g. Cloudflare cache rules) may still cache `/ai/app.js` / `/ai/style.css`
for hours (observed `max-age=14400`), serving a stale client after a deploy.
Purge those two URLs after deploying, or set the cache rule for `/ai/*` to
*Bypass cache*. On the phone, per-site data can also be cleared (Chrome:
⋮ → Settings → Privacy and security → Site settings → your host → Delete data);
an Incognito tab bypasses cache entirely and is the quickest way to tell cache
problems from real ones.

## Tests

```bash
go test ./cmd/01-quick_start/ -v          # mux, fake flow, history, per-client isolation, Tavily stub
go test -race ./cmd/01-quick_start/
node --test cmd/01-quick_start/web/pcm-convert.test.js
```

All deterministic and offline: the Go tests drive `buildMux` against the scripted
fake session and stub Tavily HTTP endpoints — no network, API keys, or quota.
See the [library README](../../README.md) for how the underlying packages are used.
