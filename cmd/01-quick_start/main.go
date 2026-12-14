// Command quick_start is the runnable end-to-end example for liveagent:
// a browser page that streams microphone audio to a Gemini Live session
// (via the ws bridge at /ws), plays model audio back, and shows the
// transcript live (patched into the page over Server-Sent Events at
// /events, Datastar style). It is the web version of the README Quick
// start snippet: same tool wiring, plus a page.
//
// Run it with real API keys:
//
//	GEMINI_API_KEY=... TAVILY_API_KEY=... go run ./cmd/01-quick_start
//
// then open http://localhost:8080 and allow microphone access. Set
// LIVEAGENT_FAKE_LIVE=1 instead to run fully offline against the
// scripted fake session (typed text only; the fake emits no audio).
package main

import (
	"bytes"
	"embed"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/starfederation/datastar-go/datastar"
	"google.golang.org/genai"

	"github.com/siuyin/liveagent/bcast"
	"github.com/siuyin/liveagent/cfg"
	"github.com/siuyin/liveagent/clients"
	"github.com/siuyin/liveagent/fake"
	"github.com/siuyin/liveagent/hist"
	"github.com/siuyin/liveagent/reg"
	"github.com/siuyin/liveagent/sess"
	"github.com/siuyin/liveagent/srch"
	"github.com/siuyin/liveagent/ws"
	"github.com/siuyin/liveagent/wsframe"
)

//go:embed web/*
var webFS embed.FS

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
	conf := newConfig()
	if conf.APIKey == "" && !conf.FakeSelected() {
		log.Fatalf("[quick-start] GEMINI_API_KEY is not set (or set LIVEAGENT_FAKE_LIVE=1 for the offline fake session)")
	}
	if os.Getenv("TAVILY_API_KEY") == "" && !conf.FakeSelected() {
		log.Fatalf("[quick-start] TAVILY_API_KEY is not set (or set LIVEAGENT_FAKE_LIVE=1 for the offline fake session)")
	}

	port := listenPort()

	mode := "Using Live API"
	if conf.FakeSelected() {
		mode = "Using Fake API"
	}

	log.Printf("[quick-start] listening on :%s (%s)", port, mode)
	log.Fatal(http.ListenAndServe(":"+port, buildMux()))
}

// listenPort returns the PORT environment variable, or 8080 when unset.
func listenPort() string {
	if port := os.Getenv("PORT"); port != "" {
		return port
	}

	return "8080"
}

// newConfig builds the session config from the environment: GEMINI_API_KEY
// for real sessions, and the LIVEAGENT_* variables naming the model, voice,
// and fake-session overrides.
func newConfig() cfg.Config {
	return cfg.Config{
		APIKey:            os.Getenv("GEMINI_API_KEY"),
		SystemInstruction: "You are a helpful voice assistant with web search. Whenever the user asks about the weather or anything current or factual, call tavily_search with a good query and answer from its result. If search fails, say so briefly and offer to try another query.",
		Tools:             toolDeclarations,

		EnvModel:   "LIVEAGENT_LIVE_MODEL",
		EnvVoice:   "LIVEAGENT_LIVE_VOICE",
		EnvFake:    "LIVEAGENT_FAKE_LIVE",
		FakeScript: fakeScript,
	}
}

// buildMux assembles the routes: embedded static page/assets at /, the
// WebSocket voice bridge at /ws, and transcript updates over SSE at /events.
// Transcript state is per client (see clients.ClientSessions): every
// browser tab connects with its own ?client= id and only ever sees its
// own transcript.
func buildMux() http.Handler {
	cs := clients.NewClientSessions()

	mux := http.NewServeMux()
	mux.Handle("/", staticHandler())
	mux.Handle("/events", eventsHandler(cs))
	mux.HandleFunc("/transcript/clear", clearTranscriptHandler(cs))
	mux.HandleFunc("/transcript/user", userTextHandler(cs))
	mux.Handle("/ws", wsBridge(cs))

	return mux
}

// wsBridge is the /ws handler: one Live session per browser WebSocket,
// streaming model audio and transcriptions back to that browser. The
// connection must carry the page's ?client= id so its transcriptions land
// in that client's transcript only.
func wsBridge(cs *clients.ClientSessions) http.Handler {
	conf := newConfig()

	bridge := ws.Handler(ws.Options{
		Config:   conf,
		Registry: toolRegistry(conf.FakeSelected()),
		Handlers: func(r *http.Request, conn *websocket.Conn) sess.Handlers {
			state := cs.ForID(clients.ClientID(r))
			return sess.Handlers{
				OnAudio: func(pcm []byte) {
					wsframe.WriteAudio(conn, pcm)
				},
				OnTranscription: func(role, text string, interim bool) {
					wsframe.WriteTranscription(conn, role, text, interim)
					state.Hist.Add(role, text, interim)
					state.Bcast.Publish(state.Hist.Snapshot())
				},
			}
		},
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if clients.ClientID(r) == "" {
			http.Error(w, "missing client id", http.StatusBadRequest)
			return
		}

		bridge.ServeHTTP(w, r)
	})
}

// staticHandler serves the embedded web/ assets with no-cache so edits and
// the AudioWorklet module are never served stale during development.
func staticHandler() http.Handler {
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		// The embed path is compile-time fixed; failure here is a bug.
		log.Fatalf("[quick-start] web assets: %v", err)
	}

	files := http.FileServerFS(sub)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
}

// toolRegistry registers the tavily_search tool from the README quick
// start. In fake mode the handler is the canned stub (no network or key);
// in real mode it calls the Tavily API (see srch package).
func toolRegistry(canned bool) *reg.Reg {
	var handler func(map[string]any) (map[string]any, error)
	if canned {
		handler = srch.CannedTavilySearch
	} else {
		handler = srch.HandleTavilySearch
	}

	return reg.New(reg.Tool{
		Name:    "tavily_search",
		Handler: handler,
	})
}

// introPrompt is sent by web/app.js on every new session so the model
// responds first. The fake script recognizes it and greets back instead
// of echoing it. Keep the literal in sync with INTRO_PROMPT in app.js.
const introPrompt = "Briefly introduce yourself"

// fakeScript drives the fake session (LIVEAGENT_FAKE_LIVE=1): the intro
// prompt gets a greeting, "search <query>" (or "ping") triggers the
// tavily_search tool flow against the canned handler, anything else is
// echoed back.
func fakeScript() fake.Script {
	return fake.Script{
		OnText:         onScriptText,
		OnToolResponse: onScriptToolResponse,
	}
}

func onScriptText(e fake.Emitter, text string) {
	if text == introPrompt {
		e.Text("Hi! I'm a voice assistant with web search — ask me anything.")
		return
	}
	if query, ok := strings.CutPrefix(text, "search "); ok {
		e.ToolCall("tavily_search", map[string]any{"query": strings.TrimSpace(query)})
		return
	}
	if text == "ping" {
		e.ToolCall("tavily_search", map[string]any{"query": "ping"})
		return
	}
	e.Text("echo: " + text)
}

func onScriptToolResponse(e fake.Emitter, name string, resp map[string]any) {
	if name != "tavily_search" {
		e.Text("unexpected response")
		return
	}
	if answer, ok := resp["answer"].(string); ok {
		e.Text(answer)
		return
	}
	e.Text("unexpected response")
}

// clearTranscriptHandler empties the caller's transcript and broadcasts
// the empty snapshot so its transcript window resets to its placeholder.
func clearTranscriptHandler(cs *clients.ClientSessions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if clients.ClientID(r) == "" {
			http.Error(w, "missing client id", http.StatusBadRequest)
			return
		}

		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		state := cs.ForID(clients.ClientID(r))
		state.Hist.Clear()
		state.Bcast.Publish(state.Hist.Snapshot())
		w.WriteHeader(http.StatusOK)
	}
}

// userTextHandler records one typed message as a final user entry in the
// caller's transcript. Typed turns never come back as input transcriptions
// from the Live API (those cover audio input), so the page posts the text
// here — before sending it over the session socket — to show it under
// "You" like spoken turns. The body is the raw message text.
func userTextHandler(cs *clients.ClientSessions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if clients.ClientID(r) == "" {
			http.Error(w, "missing client id", http.StatusBadRequest)
			return
		}

		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
		if err != nil {
			http.Error(w, "read body", http.StatusBadRequest)
			return
		}

		text := strings.TrimSpace(string(body))
		if text == "" {
			http.Error(w, "empty text", http.StatusBadRequest)
			return
		}

		state := cs.ForID(clients.ClientID(r))
		state.Hist.Add("user", text, false)
		state.Bcast.Publish(state.Hist.Snapshot())
		w.WriteHeader(http.StatusOK)
	}
}

// eventsHandler streams transcript fragments over SSE (Datastar): the
// subscribed client immediately receives its current history, then a
// fresh full-history fragment on every one of its transcriptions. The
// ?client= id selects which client's transcript to stream.
func eventsHandler(cs *clients.ClientSessions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if clients.ClientID(r) == "" {
			http.Error(w, "missing client id", http.StatusBadRequest)
			return
		}

		state := cs.ForID(clients.ClientID(r))
		cs.AddSub(state)
		defer cs.RemoveSub(state)

		bcast.SetSSEHeaders(w)

		sse := datastar.NewSSE(w, r)
		ch, unsub := state.Bcast.Subscribe()
		defer unsub()

		patchTranscript(sse, state.Hist.Snapshot())

		// Heartbeat comments keep idle SSE streams alive through reverse
		// proxies with read timeouts (e.g. nginx proxy_read_timeout).
		heartbeat := time.NewTicker(30 * time.Second)
		defer heartbeat.Stop()

		for {
			select {
			case <-r.Context().Done():
				return
			case entries := <-ch:
				patchTranscript(sse, entries)
			case <-heartbeat.C:
				_, _ = w.Write([]byte(": keepalive\n\n"))

				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
			}
		}
	}
}

// patchTranscript renders the full transcript history as an HTML fragment
// and patches it into the subscriber's page.
func patchTranscript(sse *datastar.ServerSentEventGenerator, entries []hist.TranscriptEntry) {
	var buf bytes.Buffer
	if err := transcriptFragmentTmpl.Execute(&buf, entries); err != nil {
		log.Printf("[quick-start] render transcript: %v", err)
		return
	}
	if err := sse.PatchElements(buf.String()); err != nil {
		log.Printf("[quick-start] patch transcript: %v", err)
	}
}

var transcriptFragmentTmpl = template.Must(template.New("frag").Parse(`
<main class="grid" id="transcript-view">
  <article class="card" id="transcript-card">
    <h2>Transcript</h2>
    <div id="transcript-scroll" class="transcript-scroll">
    {{if .}}
      {{range .}}
        <p class="transcript-entry who-{{.Role}}"><span class="who">{{if eq .Role "user"}}You{{else}}LiveAgent{{end}}:</span> {{.Text}}{{if .Interim}} <span class="interim">…</span>{{end}}</p>
      {{end}}
    {{else}}
      <p class="empty">No transcript yet — start a voice session and ask a question.</p>
    {{end}}
    </div>
  </article>
</main>
`))
