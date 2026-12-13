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

Your code supplies the Gemini API key, the system instruction, the tool declarations (`[]*genai.Tool`), and the tool handlers. There is no binary to run — wire `sess.Connect` (or the `ws` handler) into your application.

## Quick start

Register a tool handler under the same name as its function declaration, configure a session, connect, and run the receive loop:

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

var weatherTools = []*genai.Tool{
	{FunctionDeclarations: []*genai.FunctionDeclaration{
		{Name: "get_weather", Description: "Get the current weather for a city"},
	}},
}

func main() {
	ctx := context.Background()

	tools := reg.New(reg.Tool{
		Name: "get_weather",
		Handler: func(args map[string]any) (map[string]any, error) {
			return map[string]any{"temp_c": 21}, nil
		},
	})

	conf := cfg.Config{
		APIKey:            os.Getenv("GEMINI_API_KEY"),
		SystemInstruction: "You are a helpful weather voice assistant.",
		Tools:             weatherTools,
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
- Sends (`SendText`/`SendAudio`) are safe for concurrent use with `Run`; `Run` returns when the connection ends, the context is cancelled, or `Close` is called (`Close` is idempotent, and `Run` closes the session on return).
- `Handlers` callbacks run sequentially on the `Run` goroutine, in receive order — they must not block indefinitely (this includes tool handlers, which run inline during dispatch).
- Audio sent via `SendAudio` must be PCM16 mono at 16 kHz (`cfg.DefaultAudioMIMEType` = `audio/l16;rate=16000`); empty chunks are ignored.

## Browser WebSocket bridge

`ws.Handler` creates a session per WebSocket connection and forwards frames:

| Direction | Frame | Meaning |
|-----------|-------|---------|
| in | binary | PCM16 mono 16 kHz audio, forwarded as-is |
| in | text `{"text": "..."}` | forwarded as a user text turn |
| out | binary | model audio, via `Handlers.OnAudio` |
| out | text | whatever your `Handlers.OnTranscription` writes |

```go
mux := http.NewServeMux()
mux.Handle("/ws", ws.Handler(ws.Options{
	Config:   conf,
	Registry: tools,
	Handlers: func(conn *websocket.Conn) sess.Handlers {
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
| `EnvFake` / `FakeScript` | When the named env var is `1`, use the scripted fake session instead of a network connection; `FakeScript` must be set | — |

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

## Packages

| Package | Contents |
|---------|----------|
| `cfg` | Session configuration: defaults, `Resolve()`, `FakeSelected()` |
| `sess` | Live session: `Connect`, `Run`, `SendText`, `SendAudio`, `Handlers` |
| `reg` | Tool registry: `New`, `Dispatch`, `Names` |
| `fake` | Scripted in-process session for deterministic tests |
| `ws` | Browser WebSocket bridge: `Handler(Options)` |

## Development

```bash
go build ./... && go vet ./... && go test ./...
```

See [AGENTS.md](AGENTS.md) for code style, testing, and concurrency rules.
