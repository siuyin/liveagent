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
	"encoding/json"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/starfederation/datastar-go/datastar"
	"google.golang.org/genai"

	"github.com/siuyin/liveagent/cfg"
	"github.com/siuyin/liveagent/fake"
	"github.com/siuyin/liveagent/reg"
	"github.com/siuyin/liveagent/sess"
	"github.com/siuyin/liveagent/ws"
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
// idle-timeout, and fake-session overrides.
func newConfig() cfg.Config {
	return cfg.Config{
		APIKey:            os.Getenv("GEMINI_API_KEY"),
		SystemInstruction: "You are a helpful voice assistant with web search. Whenever the user asks about the weather or anything current or factual, call tavily_search with a good query and answer from its result. If search fails, say so briefly and offer to try another query.",
		Tools:             toolDeclarations,

		EnvModel:       "LIVEAGENT_LIVE_MODEL",
		EnvVoice:       "LIVEAGENT_LIVE_VOICE",
		EnvFake:        "LIVEAGENT_FAKE_LIVE",
		EnvIdleTimeout: "LIVEAGENT_IDLE_TIMEOUT",
		FakeScript:     fakeScript,
	}
}

// buildMux assembles the routes: embedded static page/assets at /, the
// WebSocket voice bridge at /ws, and transcript updates over SSE at /events.
// Transcript state is per client (see clientSessions): every browser tab
// connects with its own ?client= id and only ever sees its own transcript.
func buildMux() http.Handler {
	clients := newClientSessions()

	mux := http.NewServeMux()
	mux.Handle("/", staticHandler())
	mux.Handle("/events", eventsHandler(clients))
	mux.HandleFunc("/transcript/clear", clearTranscriptHandler(clients))
	mux.HandleFunc("/transcript/user", userTextHandler(clients))
	mux.Handle("/ws", wsBridge(clients))

	return mux
}

// wsBridge is the /ws handler: one Live session per browser WebSocket,
// streaming model audio and transcriptions back to that browser. The
// connection must carry the page's ?client= id so its transcriptions land
// in that client's transcript only.
func wsBridge(clients *clientSessions) http.Handler {
	conf := newConfig()

	bridge := ws.Handler(ws.Options{
		Config:   conf,
		Registry: toolRegistry(conf.FakeSelected()),
		Handlers: func(r *http.Request, conn *websocket.Conn) sess.Handlers {
			return sessionHandlers(conn, clients.forID(clientID(r)))
		},
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if clientID(r) == "" {
			http.Error(w, "missing client id", http.StatusBadRequest)
			return
		}

		bridge.ServeHTTP(w, r)
	})
}

// sessionHandlers binds a session's callbacks to one browser connection:
// audio frames go straight to the socket; transcriptions go to the socket
// and into that client's transcript.
func sessionHandlers(conn *websocket.Conn, state *clientState) sess.Handlers {
	return sess.Handlers{
		OnAudio: func(pcm []byte) {
			writeAudio(conn, pcm)
		},
		OnTranscription: func(role, text string, interim bool) {
			if os.Getenv("LIVEAGENT_DEBUG_TRANSCRIPTION") == "1" {
				log.Printf("[quick-start] OnTranscription role=%q interim=%v text=%q", role, interim, text)
			}
			recordTranscription(conn, state, role, text, interim)
		},
	}
}

// recordTranscription delivers one transcription to the browser socket,
// stores it in the client's history, and broadcasts the updated history
// to that client's /events subscribers.
func recordTranscription(conn *websocket.Conn, state *clientState, role, text string, interim bool) {
	writeTranscription(conn, role, text, interim)
	state.hist.add(role, text, interim)
	state.bcast.publish(state.hist.snapshot())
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

func writeAudio(conn *websocket.Conn, pcm []byte) {
	if err := conn.WriteMessage(websocket.BinaryMessage, pcm); err != nil {
		log.Printf("[quick-start] write audio: %v", err)
	}
}

func writeTranscription(conn *websocket.Conn, role, text string, interim bool) {
	data, err := transcriptionFrame(role, text, interim)
	if err != nil {
		log.Printf("[quick-start] marshal transcription: %v", err)
		return
	}

	if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
		log.Printf("[quick-start] write transcription: %v", err)
	}
}

// transcriptionFrame encodes one transcription as the JSON text frame the
// page expects: {"type":"input_transcription"|"output_transcription",...}.
func transcriptionFrame(role, text string, interim bool) ([]byte, error) {
	typ := "output_transcription"
	if role == "user" {
		typ = "input_transcription"
	}

	return json.Marshal(map[string]any{
		"type":    typ,
		"role":    role,
		"text":    text,
		"interim": interim,
	})
}

// toolRegistry registers the tavily_search tool from the README quick
// start. In fake mode the handler is the canned stub (no network or key);
// in real mode it calls the Tavily API (see tavily.go).
func toolRegistry(canned bool) *reg.Reg {
	handler := handleTavilySearch
	if canned {
		handler = cannedTavilySearch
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

// transcriptEntry is one rendered transcript line.
type transcriptEntry struct {
	Role    string
	Text    string
	Interim bool
}

// history holds one client's transcript: the client's session
// transcriptions append here and the full history is re-rendered to the
// client's /events subscribers on each update. (Unbounded by design —
// this is an example app, not a production transcript store.)
//
// The Live API streams one utterance as many small final segments (and,
// for user speech, a growing interim), so add coalesces: consecutive
// final segments from the same role merge into one entry, and interim
// text is held separately in pending until its final segment arrives.
type history struct {
	mu      sync.Mutex
	entries []transcriptEntry
	pending *transcriptEntry
}

func newHistory() *history {
	return &history{}
}

// add records one transcription segment.
func (h *history) add(role, text string, interim bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if interim {
		h.addInterim(role, text)
		return
	}

	h.addFinal(role, text)
}

// addInterim replaces the pending interim text for role, committing any
// pending text from the other role first. Caller must hold h.mu.
func (h *history) addInterim(role, text string) {
	if h.pending != nil && h.pending.Role != role {
		h.commitPending()
	}
	if h.pending == nil {
		h.pending = &transcriptEntry{Role: role, Text: text, Interim: true}
		return
	}

	h.pending.Text = text
}

// addFinal commits one final segment: it closes any pending interim for
// the same role (the final wording supersedes the interim draft) and
// merges into the last entry when that entry has the same role.
// Caller must hold h.mu.
func (h *history) addFinal(role, text string) {
	if h.pending != nil && h.pending.Role == role {
		h.pending = nil
	}
	if h.pending != nil {
		h.commitPending()
	}

	h.appendFinal(role, text)
}

// commitPending moves the pending interim entry into the completed
// entries. Caller must hold h.mu.
func (h *history) commitPending() {
	h.appendFinal(h.pending.Role, h.pending.Text)
	h.pending = nil
}

// appendFinal merges a completed segment into the last entry when it has
// the same role, otherwise starts a new entry. Caller must hold h.mu.
func (h *history) appendFinal(role, text string) {
	last := len(h.entries) - 1
	if last >= 0 && h.entries[last].Role == role {
		h.entries[last].Text = joinSegments(h.entries[last].Text, text)
		return
	}

	h.entries = append(h.entries, transcriptEntry{Role: role, Text: strings.TrimSpace(text)})
}

// joinSegments joins two consecutive transcript segments with a single
// space, unless the next segment starts with punctuation.
func joinSegments(prev, next string) string {
	next = strings.TrimSpace(next)
	if next == "" {
		return prev
	}
	if strings.TrimSpace(prev) == "" {
		return next
	}
	if strings.ContainsRune(",.!?;:%)\"'", rune(next[0])) {
		return prev + next
	}

	return prev + " " + next
}

func (h *history) snapshot() []transcriptEntry {
	h.mu.Lock()
	defer h.mu.Unlock()

	out := make([]transcriptEntry, len(h.entries))
	copy(out, h.entries)
	if h.pending != nil {
		out = append(out, *h.pending)
	}

	return out
}

// clear drops every entry and any pending interim text.
func (h *history) clear() {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.entries = nil
	h.pending = nil
}

// clearTranscriptHandler empties the caller's transcript and broadcasts
// the empty snapshot so its transcript window resets to its placeholder.
func clearTranscriptHandler(clients *clientSessions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if clientID(r) == "" {
			http.Error(w, "missing client id", http.StatusBadRequest)
			return
		}

		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		state := clients.forID(clientID(r))
		state.hist.clear()
		state.bcast.publish(state.hist.snapshot())
		w.WriteHeader(http.StatusOK)
	}
}

// userTextHandler records one typed message as a final user entry in the
// caller's transcript. Typed turns never come back as input transcriptions
// from the Live API (those cover audio input), so the page posts the text
// here — before sending it over the session socket — to show it under
// "You" like spoken turns. The body is the raw message text.
func userTextHandler(clients *clientSessions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if clientID(r) == "" {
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

		state := clients.forID(clientID(r))
		state.hist.add("user", text, false)
		state.bcast.publish(state.hist.snapshot())
		w.WriteHeader(http.StatusOK)
	}
}

// broadcaster fans transcript snapshots out to /events subscribers. Slow
// subscribers drop updates rather than block publishers; the next publish
// re-renders the full history, so a dropped snapshot self-heals.
type broadcaster struct {
	mu      sync.Mutex
	clients map[chan []transcriptEntry]struct{}
	hist    *history
}

func newBroadcaster(hist *history) *broadcaster {
	return &broadcaster{
		clients: make(map[chan []transcriptEntry]struct{}),
		hist:    hist,
	}
}

func (b *broadcaster) publish(entries []transcriptEntry) {
	b.mu.Lock()
	defer b.mu.Unlock()

	for ch := range b.clients {
		select {
		case ch <- entries:
		default:
		}
	}
}

func (b *broadcaster) subscribe() (chan []transcriptEntry, func()) {
	ch := make(chan []transcriptEntry, 8)

	b.mu.Lock()
	b.clients[ch] = struct{}{}
	b.mu.Unlock()

	return ch, func() { b.removeClient(ch) }
}

func (b *broadcaster) removeClient(ch chan []transcriptEntry) {
	b.mu.Lock()
	defer b.mu.Unlock()

	delete(b.clients, ch)
}

// clientIdleTimeout is how long a client state with no /events
// subscribers survives before clientSessions.forID sweeps it. An open
// page holds an SSE subscription for its whole lifetime, so live tabs
// are never swept; only closed tabs (phone switched away, tab closed)
// age out.
const clientIdleTimeout = 5 * time.Minute

// clientState is one browser tab's transcript world: its history and the
// broadcaster fanning snapshots out to its /events subscribers.
type clientState struct {
	hist     *history
	bcast    *broadcaster
	subs     int
	lastSeen time.Time
}

// clientSessions owns the per-client transcript states, keyed by the
// ?client= id every page sends on /events, /ws, and /transcript/clear.
// Browser tabs use a sessionStorage id, so devices — and tabs on the
// same device — never see each other's transcripts.
type clientSessions struct {
	mu     sync.Mutex
	states map[string]*clientState
}

func newClientSessions() *clientSessions {
	return &clientSessions{states: make(map[string]*clientState)}
}

// clientID extracts the ?client= routing id from r ("" when absent).
func clientID(r *http.Request) string {
	return r.URL.Query().Get("client")
}

// forID returns the client's state, creating it on first use and
// touching its last-seen time. Idle unsubscribed states are swept first.
func (cs *clientSessions) forID(id string) *clientState {
	cs.mu.Lock()
	defer cs.mu.Unlock()

	cs.sweepLocked(time.Now())

	state, ok := cs.states[id]
	if !ok {
		hist := newHistory()
		state = &clientState{hist: hist, bcast: newBroadcaster(hist)}
		cs.states[id] = state
	}

	state.lastSeen = time.Now()
	return state
}

// addSub records one more /events subscriber for the client.
func (cs *clientSessions) addSub(state *clientState) {
	cs.mu.Lock()
	defer cs.mu.Unlock()

	state.subs++
	state.lastSeen = time.Now()
}

// removeSub records a departed /events subscriber for the client.
func (cs *clientSessions) removeSub(state *clientState) {
	cs.mu.Lock()
	defer cs.mu.Unlock()

	state.subs--
	if state.subs < 0 {
		state.subs = 0
	}

	state.lastSeen = time.Now()
}

// sweepLocked deletes states with no subscribers idle longer than
// clientIdleTimeout. Caller must hold cs.mu.
func (cs *clientSessions) sweepLocked(now time.Time) {
	for id, state := range cs.states {
		if state.subs == 0 && now.Sub(state.lastSeen) > clientIdleTimeout {
			delete(cs.states, id)
		}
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

// eventsHandler streams transcript fragments over SSE (Datastar): the
// subscribed client immediately receives its current history, then a
// fresh full-history fragment on every one of its transcriptions. The
// ?client= id selects which client's transcript to stream.
func eventsHandler(clients *clientSessions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if clientID(r) == "" {
			http.Error(w, "missing client id", http.StatusBadRequest)
			return
		}

		state := clients.forID(clientID(r))
		clients.addSub(state)
		defer clients.removeSub(state)

		setSSEHeaders(w)

		sse := datastar.NewSSE(w, r)
		ch, unsub := state.bcast.subscribe()
		defer unsub()

		patchTranscript(sse, state.hist.snapshot())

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

// setSSEHeaders prepares the response for a long-lived Server-Sent Events
// stream, disabling HTTP/3 (Chrome ERR_QUIC_PROTOCOL_ERROR) and proxies.
func setSSEHeaders(w http.ResponseWriter) {
	w.Header().Set("Alt-Svc", "clear")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Content-Type", "text/event-stream")
}

// patchTranscript renders the full transcript history as an HTML fragment
// and patches it into the subscriber's page.
func patchTranscript(sse *datastar.ServerSentEventGenerator, entries []transcriptEntry) {
	var buf bytes.Buffer
	if err := transcriptFragmentTmpl.Execute(&buf, entries); err != nil {
		log.Printf("[quick-start] render transcript: %v", err)
		return
	}
	if err := sse.PatchElements(buf.String()); err != nil {
		log.Printf("[quick-start] patch transcript: %v", err)
	}
}
