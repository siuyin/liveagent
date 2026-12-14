# LiveAgent

A reusable Go library for building Gemini Live voice-agent sessions: connect to the Live API, stream audio/text in, dispatch model tool calls to handlers your application registers, and stream audio/transcriptions out via callbacks. It also includes a browser WebSocket bridge and a scripted fake session for deterministic tests without any network access.

**Module:** `github.com/siuyin/liveagent` (Go 1.26) · **License:** [Apache-2.0](LICENSE)

## Features

- **Live sessions** (`sess`) — PCM audio and text in (`SendAudio`/`SendText`); model audio and input/output transcriptions out (`Handlers.OnAudio`/`OnTranscription`), with sliding-window context compression for long sessions.
- **Tool calls** (`reg`) — register a handler per tool name; model calls are dispatched synchronously and their responses sent back before reading the next message. Handler errors (and unknown tools) are returned to the model as `{"error": ...}`.
- **Browser bridge** (`ws`) — an HTTP handler that connects a browser WebSocket to a per-connection session.
- **Deterministic fake** (`fake`) — a scripted in-process session selected by environment variable, for tests with no API key, network, or quota.

## Installation

```bash
go get github.com/siuyin/liveagent
```

Your code supplies the Gemini API key, the system instruction, the tool declarations (`[]*genai.Tool`), and the tool handlers. There is no library binary to run — wire `sess.Connect` (or the `ws` handler) into your application. For a runnable end-to-end example (a browser voice app), see [`cmd/01-quick_start`](cmd/01-quick_start) and [Run the example web app](#run-the-example-web-app) below.

## Quick start

Register a tool handler under the same name as its function declaration, configure a session, connect, and run the receive loop. This snippet is runnable as-is in [`cmd/01-quick_start`](cmd/01-quick_start) — as a web app that plays model audio back in the browser (see [Run the example web app](#run-the-example-web-app)):

```go
package main

import (
	"context"
	"log"
	"os"

	"google.golang.org/genai"

	"github.com/siuyin/liveagent/cfg"
	"github.com/siuyin/liveagent/reg"
	"github.com/siuyin/liveagent/sess"
)

var toolDeclarations = []*genai.Tool{
	{FunctionDeclarations: []*genai.FunctionDeclaration{
		{
			Name:        "tavily_search",
			Description: "Searches the web for current information using Tavily. Use whenever the user asks about weather, news, or any current or factual question.",
			ParametersJsonSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{"type": "string", "description": "The search query to look up on the web"},
				},
				"required": []string{"query"},
			},
		},
	}},
}

func main() {
	ctx := context.Background()

	// handleTavilySearch (cmd/01-quick_start/tavily.go) POSTs the query to
	// the Tavily API and returns {answer, results} for the model.
	tools := reg.New(reg.Tool{
		Name:    "tavily_search",
		Handler: handleTavilySearch,
	})

	conf := cfg.Config{
		APIKey:            os.Getenv("GEMINI_API_KEY"),
		SystemInstruction: "You are a helpful voice assistant with web search. Whenever the user asks about the weather or anything current or factual, call tavily_search with a good query and answer from its result. If search fails, say so briefly and offer to try another query.",
		Tools:             toolDeclarations,
	}

	s, err := sess.Connect(ctx, conf, tools)
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()

	go func() {
		if err := s.SendText("What's the weather like?"); err != nil {
			log.Printf("send text: %v", err)
		}
	}()

	err = s.Run(ctx, sess.Handlers{
		OnAudio: func(pcm []byte) { /* play PCM16 mono audio to the user */ },
		OnTranscription: func(role, text string, interim bool) {
			log.Printf("%s: %s", role, text)
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
```

Notes:

- `sess.Connect` resolves the config and defaults the model to `gemini-4-live` and the voice to `Elio` when unset (see [Configuration](#configuration)).
- Sessions close automatically after 2 minutes without user activity (text, non-silent voice audio, or a user input transcription) by default; `Run` then returns `sess.ErrIdleTimeout`. Configure via `cfg.Config.IdleTimeout`/`EnvIdleTimeout` (env var holds a Go duration such as `"30s"`; `"0"` or a negative explicit value disables) — see [Configuration](#configuration).
- Sliding-window context compression is off by default; enable it by setting `cfg.Config.EnvContextWindowCompression` to the name of an environment variable that equals `1` (see [Configuration](#configuration)).
- Sends (`SendText`/`SendAudio`) are safe for concurrent use with `Run`; `Run` returns when the connection ends, the context is cancelled, or `Close` is called (`Close` is idempotent, and `Run` closes the session on return).
- `Handlers` callbacks run sequentially on the `Run` goroutine, in receive order — they must not block indefinitely (this includes tool handlers, which run inline during dispatch).
- Audio sent via `SendAudio` must be PCM16 mono at 16 kHz (`cfg.DefaultAudioMIMEType` = `audio/l16;rate=16000`); empty chunks are ignored.

## Run the example web app

[`cmd/01-quick_start`](cmd/01-quick_start) is the snippet above turned into a web app: it serves a page (`web/`) that captures microphone audio (16 kHz PCM16 via an AudioWorklet), streams it to a Live session over the `ws` bridge at `/ws`, plays model audio (24 kHz PCM16) back, and shows the transcript live (patched into the page over Server-Sent Events at `/events`, Datastar style). Typed messages are recorded under “You” via `POST /transcript/user` (the Live API transcribes audio input but never echoes text turns back). Full details — routes, per-tab transcript isolation, deployment behind a proxy, and tests — are in [`cmd/01-quick_start/README.md`](cmd/01-quick_start/README.md).

```bash
GEMINI_API_KEY=... TAVILY_API_KEY=... go run ./cmd/01-quick_start
# then open http://localhost:8080 and allow microphone access
```

The assistant's only tool is `tavily_search`: the model calls it for weather, news, and other current/factual questions, and the app queries the [Tavily](https://tavily.com) API (`cmd/01-quick_start/tavily.go`, key from `TAVILY_API_KEY`; `TAVILY_BASE_URL` overrides the endpoint for stubs/tests).

Optional environment: `PORT` (default `8080`), `LIVEAGENT_LIVE_MODEL`, `LIVEAGENT_LIVE_VOICE`, `LIVEAGENT_IDLE_TIMEOUT` (Go duration such as `30s`/`2m`, default `2m`; `0` disables). Browsers only expose the microphone in a secure context — `http://localhost` counts, a LAN IP over plain HTTP does not (use HTTPS or an SSH tunnel). If microphone access is denied, the page continues text-only.

### Fake mode (no API key)

```bash
LIVEAGENT_FAKE_LIVE=1 go run ./cmd/01-quick_start
# then open http://localhost:8080
```

Runs fully offline against the scripted fake session (`cfg.Config.EnvFake`): typed text is echoed back, and typing `search weather in New York` runs the `tavily_search` tool flow against a canned stub handler (transcript: "Stub answer for: weather in New York."). Transcripts only — the fake emits no audio, and captured microphone audio is ignored. Without `GEMINI_API_KEY` and `TAVILY_API_KEY`, and without `LIVEAGENT_FAKE_LIVE=1`, the app exits with an error at startup. A tab's transcript is retained when its voice session ends (manual stop, disconnect, or idle timeout) so it can still be read afterwards, and is cleared when the next session starts: every browser tab (and device) has an independent transcript, keyed by a per-tab `sessionStorage` id the page sends as `?client=` on `/events`, `/ws`, `/transcript/user`, and `/transcript/clear` (requests without it are rejected with 400). To use fake mode in your own application, see [Testing without the network](#testing-without-the-network).

### Behind a reverse proxy (path prefix)

The example page builds every URL relative to its own path, so it works mounted under any prefix as long as the proxy strips the prefix before forwarding (e.g. nginx `location /ai/` with a trailing slash on `proxy_pass`). See [`cmd/01-quick_start/README.md`](cmd/01-quick_start/README.md#behind-a-reverse-proxy-path-prefix) for the full nginx config and notes — trailing-slash URL, SSE keepalive comments, HTTPS for microphone access, and the CDN cache-rule gotcha that can serve a stale `app.js` for hours.

## Browser WebSocket bridge

`ws.Handler` creates a session per WebSocket connection and forwards frames:

| Direction | Frame | Meaning |
|-----------|-------|---------|
| in | binary | PCM16 mono 16 kHz audio, forwarded as-is |
| in | text `{"text": "..."}` | forwarded as a user text turn |
| out | binary | model audio, via `Handlers.OnAudio` |
| out | text | whatever your `Handlers.OnTranscription` writes |
| out | text `{"type":"idle_timeout","remaining_ms":...}` | sent by the bridge every 5 seconds while the idle timeout is enabled, so pages can log/display the countdown (the example page logs it to the browser console) |

```go
mux := http.NewServeMux()
mux.Handle("/ws", ws.Handler(ws.Options{
	Config:   conf,
	Registry: tools,
	Handlers: func(r *http.Request, conn *websocket.Conn) sess.Handlers {
		return sess.Handlers{
			OnTranscription: func(role, text string, interim bool) {
				typ := "output_transcription"
				if role == "user" {
					typ = "input_transcription"
				}
				data, _ := json.Marshal(map[string]any{
					"type": typ, "text": text, "interim": interim,
				})
				_ = conn.WriteMessage(websocket.TextMessage, data)
			},
		}
	},
}))
```

The session's `Run` loop runs in its own goroutine and invokes your handlers from there — write to `conn` only from those callbacks (or guard writes yourself). The default upgrader accepts any origin (`CheckOrigin` always true); pass `Options.Upgrader` to restrict origins in production.

## Configuration

`cfg.Config` fields can name environment variables (your application chooses the prefixes, e.g. `MYAPP_LIVE_MODEL`); leave a field empty to disable that lookup. Precedence for model/voice: **explicit value > env var > default**.

| Field | Purpose | Default |
|-------|---------|---------|
| `APIKey` | Gemini Live API key passed to the genai client (the library never reads an env var for this itself) | — (required for real sessions) |
| `ModelName` / `EnvModel` | Model name / env var overriding it | `gemini-4-live` |
| `VoiceName` / `EnvVoice` | Voice name / env var overriding it | `Elio` |
| `SystemInstruction` | System prompt sent to the model | — |
| `Tools` | Tool declarations (`[]*genai.Tool`) | — |
| `EnvFake` / `FakeScript` | When the named env var is `1`, use the scripted fake session instead of a network connection; `FakeScript` must be set | — (the `cmd/01-quick_start` example uses `LIVEAGENT_FAKE_LIVE`) |
| `IdleTimeout` / `EnvIdleTimeout` | Close the session after this long without user activity (successful `SendText`, speech-like `SendAudio`, or a user input transcription); silent/background-noise audio chunks do not count. The env var holds a Go duration (`"30s"`, `"2m"`); `"0"` (or a negative explicit value) disables | `2m` |
| `EnvContextWindowCompression` | Sliding-window context compression for long sessions is enabled when the named env var is `1`; otherwise compression is off | off |

## Testing without the network

Set `EnvFake` to the name of a variable your tests set to `1`, and supply a `FakeScript` factory (each session gets a fresh script). The fake echoes user text by default and ignores audio; drive it with `Emitter.Text` and `Emitter.ToolCall`:

```go
conf := cfg.Config{
	EnvFake: "MYAPP_FAKE_LIVE",
	FakeScript: func() fake.Script {
		return fake.Script{
			OnText: func(e fake.Emitter, text string) {
				e.Text("echo: " + text)
			},
		}
	},
}
```

```bash
MYAPP_FAKE_LIVE=1 go test ./...
```

The example web app (`cmd/01-quick_start`) follows the same pattern — its tests drive the real mux against the fake session and stub Tavily endpoints, fully offline — and its PCM conversion helpers are covered under Node (`node --test cmd/01-quick_start/web/pcm-convert.test.js`). See [`cmd/01-quick_start/README.md`](cmd/01-quick_start/README.md#tests).

## Packages

| Package | Contents |
|---------|----------|
| `cfg` | Session configuration: defaults, `Resolve()`, `FakeSelected()` |
| `sess` | Live session: `Connect`, `Run`, `SendText`, `SendAudio`, `Handlers` |
| `reg` | Tool registry: `New`, `Dispatch`, `Names` |
| `fake` | Scripted in-process session for deterministic tests |
| `ws` | Browser WebSocket bridge: `Handler(Options)` |

## Docker

The example web app ships as a container image: [`cmd/01-quick_start/Dockerfile`](cmd/01-quick_start/Dockerfile) is a multi-stage build (official `golang:1.26` builder → `gcr.io/distroless/static-debian12:nonroot`, static binary, uid 65534, no shell), built with the **repository root** as context because the example imports the library packages. Build and push with Skaffold ([skaffold-liveagent-demo.yaml](skaffold-liveagent-demo.yaml), image `siuyin/liveagent-demo`):

```bash
docker login   # as the Docker Hub user that owns the image
skaffold build -f skaffold-liveagent-demo.yaml --push=false   # build only; note the reported tag

docker run -d --rm --name qs-smoke --read-only --cap-drop=ALL \
  -e LIVEAGENT_FAKE_LIVE=1 -p 18080:8080 siuyin/liveagent-demo:<tag>   # smoke test
docker run -d --rm --name qs-live --read-only --cap-drop=ALL \
  -e GEMINI_API_KEY -e TAVILY_API_KEY  -p 8080:8080 siuyin/liveagent-demo:<tag>   # live test

skaffold build -f skaffold-liveagent-demo.yaml --push=true
``

The image is published as `siuyin/liveagent-demo` on Docker Hub (a git-SHA tag per build, plus `latest`). Secrets are never baked in — supply them as runtime environment variables (`GEMINI_API_KEY`, `TAVILY_API_KEY`, optional `PORT` and `LIVEAGENT_FAKE_LIVE=1`; see [`cmd/01-quick_start/README.md`](cmd/01-quick_start/README.md#environment-variables)) — and the root `.dockerignore` keeps `secret.env` and other local files out of the build context. The app reads `PORT` (default 8080) and writes no files, so it runs read-only as nonroot. For a local `docker run` with the required environment variables, see [DOCKER.md](DOCKER.md).

## Development

```bash
go build ./... && go vet ./... && go test ./...
```

See [AGENTS.md](AGENTS.md) for code style, testing, and concurrency rules
