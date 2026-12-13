# LiveAgent — AGENTS.md

## Project Overview

LiveAgent is a reusable Go library providing a Gemini Live voice-agent session: connect to the Live API, stream audio/text in, dispatch model tool calls to application-registered handlers, and stream audio/transcriptions out via callbacks. It was extracted from TasteBud's `internal/agent` (`live.go`/`fake_live.go`, generic core only).

**Module:** `github.com/siuyin/liveagent` (Go 1.26). **Library dependencies:** `google.golang.org/genai`, `github.com/gorilla/websocket` only (the `cmd/01-quick_start` example additionally uses `github.com/starfederation/datastar-go`). The library itself has no `main` package — applications supply the API key, system instruction, tool declarations (`[]*genai.Tool`), and tool handlers, then wire up `sess.Connect` or the `ws` handler themselves; the sole exception is the `cmd/01-quick_start` example web app. Never commit API keys or secrets to this repo.

## Key Directories

| Directory | Contents |
|-----------|----------|
| `cfg/` | Session configuration: `Config`, defaults, `Resolve()`, `FakeSelected()` |
| `sess/` | Live session: `Connect`, `Run`, `SendText`, `SendAudio`, `Handlers`, `buildConnectConfig` |
| `reg/` | Tool registry: dispatch model tool calls to registered handlers by name |
| `fake/` | Scripted in-process session for deterministic tests (`Session`, `Script`, `Emitter`) |
| `ws/` | Browser WebSocket bridge: `Handler(Options)` |
| `cmd/01-quick_start/` | Runnable example web app (README quick-start as a browser voice app: embedded page in `web/`, `/ws` bridge, `/events` Datastar-SSE transcript (scrollable, role-colored entries in `web/`), `tavily_search` tool in `tavily.go`; real keys via `GEMINI_API_KEY`+`TAVILY_API_KEY`, offline fake via `LIVEAGENT_FAKE_LIVE=1`) |
| `e2e/` | Playwright browser tests + harness server (`server/`, fake session) |

The repo root holds only `go.mod`/`go.sum`/`LICENSE` — no `.go` files. Dependency order (acyclic): `reg` and `fake` are leaves; `cfg` imports `fake`; `sess` imports `cfg`, `fake`, `reg`; `ws` imports `cfg`, `reg`, `sess`.

**API map (entry points):**

- `cfg.Config` + `Resolve()` — model/voice defaults and env overrides; `FakeSelected()` reports the scripted-fake env selection.
- `sess.Connect(ctx, cfg.Config, *reg.Reg)` — opens a real or fake session; `Session.Run` receives model events, `SendText`/`SendAudio` send user input, `Handlers{OnAudio, OnTranscription}` receive output.
- `reg.New(reg.Tool{Name, Handler})`, `Reg.Dispatch(name, args)`, `Reg.Names()` — tool-call dispatch.
- `fake.New(fake.Script{OnText, OnToolResponse})` — scripted conn driven by `Emitter.Text`/`Emitter.ToolCall`.
- `ws.Handler(ws.Options{Config, Registry, Handlers})` — HTTP handler bridging a browser WebSocket to a per-connection session.

## Environment Variables

Environment handling is indirect: `cfg.Config` fields *name* the variables, so applications choose their own prefixes (e.g. `MYAPP_LIVE_MODEL`). Leave a field empty to disable that lookup.

| `cfg.Config` field | Purpose | Default / example |
|--------------------|---------|-------------------|
| `APIKey` | Gemini Live API key, passed to the genai client (the library never reads an env var for this itself; apps typically pass `os.Getenv("GEMINI_API_KEY")`) | Required for real sessions |
| `EnvModel` | Env var overriding the model when `ModelName` is unset | `cfg.DefaultModelName` = `gemini-4-live` |
| `EnvVoice` | Env var overriding the voice when `VoiceName` is unset | `cfg.DefaultVoiceName` = `Elio` |
| `EnvFake` | When this env var is `1`, `sess.Connect` uses the scripted fake session instead of a network connection; `FakeScript` must be set, else `Connect` errors | e.g. `LIVEAGENT_TEST_FAKE=1` in tests |
| `IdleTimeout` / `EnvIdleTimeout` | Closes the session after this long without user activity (successful `SendText`, speech-like `SendAudio`, or a user input transcription); `Run` returns `sess.ErrIdleTimeout`. Env var holds a Go duration (`"30s"`, `"2m"`); `"0"` (or a negative explicit value) disables | `cfg.DefaultIdleTimeout` = `2m` |

Explicit `ModelName`/`VoiceName`/`IdleTimeout` values always win over the env vars, which win over the defaults (`Config.Resolve`). Accepted browser audio format is `cfg.DefaultAudioMIMEType` (`audio/l16;rate=16000`, PCM16 mono 16 kHz).

## Build & Test

This is a library — there is nothing to `go run` (except the `cmd/01-quick_start` example). Access Go via docker (see `~/.config/opencode/AGENTS.md`, which is authoritative for docker access and cross-compile builds):

```bash
# Build, vet, and test everything
docker exec -w "/h${PWD#$HOME}" nvim bash -lc "go build ./... && go vet ./... && go test ./..."

# Single package, verbose
docker exec -w "/h${PWD#$HOME}" nvim bash -lc "go test ./sess/ -v"
docker exec -w "/h${PWD#$HOME}" nvim bash -lc "go test ./cfg/ -v"
docker exec -w "/h${PWD#$HOME}" nvim bash -lc "go test ./reg/ -v"
docker exec -w "/h${PWD#$HOME}" nvim bash -lc "go test ./fake/ -v"
docker exec -w "/h${PWD#$HOME}" nvim bash -lc "go test ./ws/ -v"
docker exec -w "/h${PWD#$HOME}" nvim bash -lc "go test ./cmd/01-quick_start/ -v"
```

## Code Style

- Add a blank line after `return nil, err` / `return nil, fmt.Errorf(...)` before the next statement to visually separate error handling from normal flow.
- No `else` blocks (including `else if` chains) — use guard clauses / early returns. See `~/.config/opencode/AGENTS.md`.
- Package names are short: 4 characters max, obvious contractions only (`cfg`, `sess`, `reg`, `fake`, `ws`). Exported types drop the redundant prefix (`reg.Reg`, `reg.New`, `reg.Handler`).
- Every package has a package-doc comment; prefix errors/logs by package (`sess: ...`, `reg: ...`, `[sess]`, `[ws]`).
- Code must be `gofmt`-clean.

## Testing Guidelines

### Unit Tests — Mandatory Coverage for All Public Functions

**Every exported function** in every package **must be exercised** by a test in a `*_test.go` file next to the code — directly, or via a flow test in its package. Examples of the current pattern:

- `cfg` — `Resolve` defaults/env-override/explicit-wins and `FakeSelected`, tested directly.
- `reg` — `Dispatch` (success, unknown tool incl. nil `Reg`, handler error), `Names` (incl. nil `Reg`), invalid-entry skipping/replacement.
- `sess` — fake-session flow end-to-end (text → tool call → tool response → transcription, unknown-tool error path, audio ignored, `Close` unblocks `Run`), fake-without-script error, and `buildConnectConfig`.
- `fake` — scripted text/tool flow, default echo, `Close` unblocks `Receive`, audio ignored.
- `ws` — full tool flow over a real local WebSocket (`httptest` server + gorilla dialer), and non-WebSocket rejection.

**Test patterns used in this project:**

- Tests are in-package (`package sess`, not `sess_test`) so they can reach unexported seams like `liveConn` and `buildConnectConfig`.
- Env manipulation via `t.Setenv` (auto-restored) with `LIVEAGENT_TEST_*` names.
- Use `fake.Script` (echo script + `reg.New` echo tool) instead of any network, API key, or quota — tests are fully deterministic and offline. The real `genai.Live.Connect` path is intentionally not unit-tested; keep new connection logic behind the `liveConn` interface so it stays fake-testable.
- Synchronize with channels and deadlines (2–5s), never fixed sleeps; collect transcripts/`Run` errors on channels.
- Use table-driven tests where appropriate.

**Run tests:** see Build & Test above (`go test ./...`, or per-package `-v`).

### E2E Tests

Two deterministic end-to-end layers, no API keys/network/quota:

- **Go** — `e2e/server/server_test.go` exercises the harness mux (`buildMux`, the same handler the Playwright binary serves): page served at `/`, WebSocket echo and tool flow at `/ws`. Runs under `go test ./...`.
- **Playwright** — `e2e/tests/` drives a real Chromium page against the harness server (`e2e/server/main.go`, fake session via `LIVEAGENT_E2E_FAKE=1`). The `webServer` config builds the binary via docker into `e2e/.bin/` (`build-server.mjs`), then starts it on port 18080. Specs use text frames only and synchronize on transcript entries via `e2e/tests/helpers.ts` (no fixed sleeps); the harness is stateless (fresh fake script per connection), so tests are order-independent.

```bash
cd e2e && npm install && npx playwright install chromium   # one-time
cd e2e && npm test                                          # all deterministic tests
```

## Concurrency

All sends on a `sess.Session` are serialized with an internal `sync.Mutex` (`Session.mu`). This includes:

- `SendClientContent` (via `SendText`)
- `SendRealtimeInput` (via `SendAudio`)
- `SendToolResponse` (via `Run`'s tool dispatch)

Sends are safe for concurrent use with `Run` — never call the underlying connection's send methods without the mutex. `Handlers` callbacks run sequentially on the `Run` goroutine, in receive order, and must not block indefinitely.

In `ws`, the session's `Run` loop runs in its own goroutine and invokes `Handlers` from there: write to the browser `*websocket.Conn` only from those callbacks (or guard writes yourself elsewhere). The WebSocket read loop is the sole caller of `SendAudio`/`SendText`.

`Close` is idempotent (`sync.Once`); `Run` defers `Close`, and `Close` unblocks a fake session's `Receive` (surfacing as `context.Canceled`, which `Run` treats as a clean stop).
