package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestNewConfigIdleTimeoutEnv(t *testing.T) {
	t.Setenv("LIVEAGENT_IDLE_TIMEOUT", "45s")

	conf := newConfig().Resolve()
	if conf.EnvIdleTimeout != "LIVEAGENT_IDLE_TIMEOUT" {
		t.Errorf("EnvIdleTimeout = %q, want LIVEAGENT_IDLE_TIMEOUT", conf.EnvIdleTimeout)
	}
	if conf.IdleTimeout != 45*time.Second {
		t.Errorf("IdleTimeout = %v, want 45s from LIVEAGENT_IDLE_TIMEOUT", conf.IdleTimeout)
	}
}

func TestPageServed(t *testing.T) {
	srv := httptest.NewServer(buildMux())
	defer srv.Close()

	body := getBody(t, srv.URL+"/")
	for _, want := range []string{`id="transcript-view"`, `id="transcript-scroll"`, `id="micToggle"`, "data-on:click", "datastar", "@get('events')", "data-attr:data-active"} {
		if !strings.Contains(body, want) {
			t.Fatalf("page missing %q:\n%s", want, body)
		}
	}
}

func TestStaticAssets(t *testing.T) {
	srv := httptest.NewServer(buildMux())
	defer srv.Close()

	cases := []struct {
		path string
		want string
	}{
		{"/app.js", "toggleVoice"},
		{"/app.js", "pageDir()"},
		{"/app.js", "sessionStorage"},
		{"/app.js", "getRandomValues"},
		{"/app.js", "transcript/user"},
		{"/app.js", "Connection failed"},
		{"/app.js", "CONNECT_RETRY_DELAYS_MS"},
		{"/app.js", "Connecting…"},
		{"/app.js", "events?client="},
		{"/pcm-processor.js", "pcm-processor"},
		{"/pcm-convert.js", "float32ToInt16"},
		{"/style.css", "transcript-scroll"},
		{"/style.css", ".who-user .who"},
		{"/style.css", ".who-model .who"},
		{"/style.css", "align-self: flex-end"},
		{"/style.css", "align-self: flex-start"},
		{"/style.css", `.badge[data-active="true"]`},
		{"/style.css", "var(--red-2)"},
		{"/app.js", "Microphone active"},
	}
	for _, tc := range cases {
		body := getBody(t, srv.URL+tc.path)
		if !strings.Contains(body, tc.want) {
			t.Fatalf("%s missing %q", tc.path, tc.want)
		}
	}

	// app.js must send the same intro prompt the fake script recognizes.
	appJS := getBody(t, srv.URL+"/app.js")
	if !strings.Contains(appJS, introPrompt) {
		t.Fatalf("/app.js missing intro prompt %q", introPrompt)
	}
	// The scroll observer must watch characterData: coalesced segments
	// morph text inside an existing entry instead of adding nodes.
	if !strings.Contains(appJS, "characterData") {
		t.Fatal("/app.js scroll observer missing characterData tracking")
	}
	// The transcript is retained when a session ends but cleared when
	// the next session starts: stopSession must not clear it, and
	// openSession must.
	segment := func(startMarker, endMarker string) string {
		start := strings.Index(appJS, startMarker)
		if start < 0 {
			t.Fatalf("/app.js missing %q", startMarker)
		}
		rest := appJS[start:]
		end := strings.Index(rest, endMarker)
		if end < 0 {
			t.Fatalf("/app.js missing %q after %q", endMarker, startMarker)
		}

		return rest[:end]
	}
	if strings.Contains(segment("async function stopSession", "let lastToggleAt"), "transcript/clear") {
		t.Fatal("/app.js clears the transcript on session end; it should be retained")
	}
	if !strings.Contains(segment("async function openSession", "function attemptConnect"), "transcript/clear?client=") {
		t.Fatal("/app.js does not clear the transcript when a new session starts")
	}

	// App URLs must be built relative to the page directory so the page
	// works behind a reverse proxy mounted under a prefix (e.g. /ai/).
	for _, bad := range []string{"fetch('/", "addModule('/", "location.host}/ws`"} {
		if strings.Contains(appJS, bad) {
			t.Fatalf("/app.js uses absolute URL %q; want pageDir()-relative", bad)
		}
	}
}

func TestEventsInitialFragment(t *testing.T) {
	srv := httptest.NewServer(buildMux())
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/events?client=client-a", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get /events: %v", err)
	}
	defer resp.Body.Close()

	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type = %q, want text/event-stream", ct)
	}

	lines := make(chan string, 64)
	go func() {
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()

	var seen strings.Builder
	timeout := time.After(5 * time.Second)
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("events stream closed before fragment; got:\n%s", seen.String())
			}
			seen.WriteString(line)
			seen.WriteString("\n")
			if strings.Contains(seen.String(), "transcript-view") {
				return
			}
		case <-timeout:
			t.Fatalf("timed out waiting for transcript fragment; got:\n%s", seen.String())
		}
	}
}

func TestWebSocketFakeFlow(t *testing.T) {
	t.Setenv("LIVEAGENT_FAKE_LIVE", "1")

	srv := httptest.NewServer(buildMux())
	defer srv.Close()

	conn, _, err := websocket.DefaultDialer.DialContext(context.Background(), wsURL(srv.URL, "client-a"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// app.js sends the intro prompt on open; the fake greets back first.
	intro, err := json.Marshal(map[string]string{"text": introPrompt})
	if err != nil {
		t.Fatalf("marshal intro: %v", err)
	}
	if err := conn.WriteMessage(websocket.TextMessage, intro); err != nil {
		t.Fatalf("write intro: %v", err)
	}
	readUntilText(t, conn, "web search")

	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"text":"search weather in New York"}`)); err != nil {
		t.Fatalf("write search: %v", err)
	}
	readUntilText(t, conn, "Stub answer for: weather in New York")

	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"text":"hello"}`)); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	readUntilText(t, conn, "echo: hello")
}

func TestHistoryAdd(t *testing.T) {
	h := newHistory()
	h.add("user", "what's the", true)
	h.add("user", "what's the weather?", true)
	h.add("user", "What's the weather?", false)
	h.add("model", "It is 21 degrees.", false)

	got := h.snapshot()
	if len(got) != 2 {
		t.Fatalf("entries = %d, want 2: %+v", len(got), got)
	}
	if got[0].Text != "What's the weather?" || got[0].Interim {
		t.Fatalf("first entry = %+v, want closed final user text", got[0])
	}
	if got[1].Role != "model" || got[1].Text != "It is 21 degrees." {
		t.Fatalf("second entry = %+v, want final model text", got[1])
	}
}

// The Live API emits one utterance as many small final segments; they
// must coalesce into one entry per consecutive same-role stretch.
func TestHistoryMergesFinalSegments(t *testing.T) {
	h := newHistory()
	h.add("model", "I'm your", false)
	h.add("model", "virtual assistant,", false)
	h.add("model", "here to help.", false)
	h.add("user", "What's the weather", false)
	h.add("user", " in New York?", false)
	h.add("model", "It is 21 degrees", false)
	h.add("model", ", according to my sensor.", false)

	got := h.snapshot()
	want := []transcriptEntry{
		{Role: "model", Text: "I'm your virtual assistant, here to help."},
		{Role: "user", Text: "What's the weather in New York?"},
		{Role: "model", Text: "It is 21 degrees, according to my sensor."},
	}
	if len(got) != len(want) {
		t.Fatalf("entries = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestHistoryInterimKeepsFinals(t *testing.T) {
	h := newHistory()
	h.add("model", "Done.", false)
	h.add("user", "wea", true)
	h.add("user", "weather?", true)

	got := h.snapshot()
	if len(got) != 2 || !got[1].Interim || got[1].Text != "weather?" {
		t.Fatalf("snapshot with pending = %+v, want model final + interim user", got)
	}
	if got[0].Text != "Done." {
		t.Fatalf("final entry altered by interim: %+v", got[0])
	}

	h.add("user", "Weather?", false)

	got = h.snapshot()
	if len(got) != 2 || got[1].Text != "Weather?" || got[1].Interim {
		t.Fatalf("snapshot after final = %+v, want closed user entry", got)
	}
}

func TestHistoryRoleSwitchCommitsInterim(t *testing.T) {
	h := newHistory()
	h.add("user", "hel", true)
	h.add("model", "Hi there.", false)

	got := h.snapshot()
	want := []transcriptEntry{
		{Role: "user", Text: "hel"},
		{Role: "model", Text: "Hi there."},
	}
	if len(got) != len(want) {
		t.Fatalf("entries = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestHistoryClear(t *testing.T) {
	h := newHistory()
	h.add("model", "Hello.", false)
	h.add("user", "partial", true)

	h.clear()

	if got := h.snapshot(); len(got) != 0 {
		t.Fatalf("snapshot after clear = %+v, want empty", got)
	}

	h.add("model", "Fresh start.", false)
	if got := h.snapshot(); len(got) != 1 || got[0].Text != "Fresh start." {
		t.Fatalf("snapshot after clear+add = %+v, want one fresh entry", got)
	}
}

func TestClearTranscriptEndpoint(t *testing.T) {
	t.Setenv("LIVEAGENT_FAKE_LIVE", "1")

	srv := httptest.NewServer(buildMux())
	defer srv.Close()

	conn, _, err := websocket.DefaultDialer.DialContext(context.Background(), wsURL(srv.URL, "client-a"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"text":"hello"}`)); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	readUntilText(t, conn, "echo: hello")

	other, _, err := websocket.DefaultDialer.DialContext(context.Background(), wsURL(srv.URL, "client-b"), nil)
	if err != nil {
		t.Fatalf("dial other: %v", err)
	}
	defer other.Close()

	if err := other.WriteMessage(websocket.TextMessage, []byte(`{"text":"bbb-only"}`)); err != nil {
		t.Fatalf("write bbb-only: %v", err)
	}
	readUntilText(t, other, "echo: bbb-only")

	// Each client's /events snapshot carries only its own transcript.
	seeded := eventsFragment(t, srv.URL+"/events?client=client-a")
	if !strings.Contains(seeded, "who-model") || !strings.Contains(seeded, "LiveAgent:") || !strings.Contains(seeded, "echo: hello") {
		t.Fatalf("seeded fragment missing client-a model entry:\n%s", seeded)
	}
	if strings.Contains(seeded, "bbb-only") {
		t.Fatalf("client-a fragment leaked client-b transcript:\n%s", seeded)
	}

	otherFrag := eventsFragment(t, srv.URL+"/events?client=client-b")
	if !strings.Contains(otherFrag, "echo: bbb-only") {
		t.Fatalf("client-b fragment missing its own entry:\n%s", otherFrag)
	}
	if strings.Contains(otherFrag, "echo: hello") {
		t.Fatalf("client-b fragment leaked client-a transcript:\n%s", otherFrag)
	}

	resp, err := http.Get(srv.URL + "/transcript/clear?client=client-a")
	if err != nil {
		t.Fatalf("get clear: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /transcript/clear = %d, want 405", resp.StatusCode)
	}

	resp, err = http.Post(srv.URL+"/transcript/clear?client=client-a", "text/plain", nil)
	if err != nil {
		t.Fatalf("post clear: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /transcript/clear = %d, want 200", resp.StatusCode)
	}

	frag := eventsFragment(t, srv.URL+"/events?client=client-a")
	if !strings.Contains(frag, "No transcript yet") {
		t.Fatalf("fragment after clear missing placeholder:\n%s", frag)
	}
	if strings.Contains(frag, "echo: hello") {
		t.Fatalf("fragment after clear still has transcript:\n%s", frag)
	}

	// Clearing client-a must not touch client-b.
	otherFrag = eventsFragment(t, srv.URL+"/events?client=client-b")
	if !strings.Contains(otherFrag, "echo: bbb-only") {
		t.Fatalf("client-b transcript cleared by client-a clear:\n%s", otherFrag)
	}
}

func TestMissingClientID(t *testing.T) {
	t.Setenv("LIVEAGENT_FAKE_LIVE", "1")

	srv := httptest.NewServer(buildMux())
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/events")
	if err != nil {
		t.Fatalf("get events: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("GET /events without client = %d, want 400", resp.StatusCode)
	}

	resp, err = http.Post(srv.URL+"/transcript/clear", "text/plain", nil)
	if err != nil {
		t.Fatalf("post clear: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("POST /transcript/clear without client = %d, want 400", resp.StatusCode)
	}

	rawWS := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	_, wsResp, err := websocket.DefaultDialer.DialContext(context.Background(), rawWS, nil)
	if err == nil {
		t.Fatal("dial /ws without client succeeded, want upgrade failure")
	}
	if wsResp == nil || wsResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("dial /ws without client status = %v, want 400", wsResp)
	}
}

func TestUserTextEndpoint(t *testing.T) {
	srv := httptest.NewServer(buildMux())
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/transcript/user?client=client-a")
	if err != nil {
		t.Fatalf("get user text: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /transcript/user = %d, want 405", resp.StatusCode)
	}

	resp, err = http.Post(srv.URL+"/transcript/user", "text/plain", strings.NewReader("typed hello"))
	if err != nil {
		t.Fatalf("post user text without client: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("POST /transcript/user without client = %d, want 400", resp.StatusCode)
	}

	resp, err = http.Post(srv.URL+"/transcript/user?client=client-a", "text/plain", strings.NewReader("  "))
	if err != nil {
		t.Fatalf("post empty user text: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("POST /transcript/user with empty text = %d, want 400", resp.StatusCode)
	}

	resp, err = http.Post(srv.URL+"/transcript/user?client=client-a", "text/plain", strings.NewReader("typed hello"))
	if err != nil {
		t.Fatalf("post user text: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /transcript/user = %d, want 200", resp.StatusCode)
	}

	frag := eventsFragment(t, srv.URL+"/events?client=client-a")
	if !strings.Contains(frag, "who-user") || !strings.Contains(frag, "You:") || !strings.Contains(frag, "typed hello") {
		t.Fatalf("fragment missing typed user entry:\n%s", frag)
	}

	other := eventsFragment(t, srv.URL+"/events?client=client-b")
	if strings.Contains(other, "typed hello") {
		t.Fatalf("typed text leaked into client-b fragment:\n%s", other)
	}
}

func TestClientSessionsSweep(t *testing.T) {
	cs := newClientSessions()

	stale := cs.forID("stale")
	stale.lastSeen = time.Now().Add(-10 * time.Minute)

	subscribed := cs.forID("subscribed")
	cs.addSub(subscribed)
	subscribed.lastSeen = time.Now().Add(-10 * time.Minute)

	cs.forID("trigger") // sweeps stale; subscribed is exempt, trigger is fresh

	cs.mu.Lock()
	defer cs.mu.Unlock()

	if _, ok := cs.states["stale"]; ok {
		t.Fatal("idle unsubscribed state was not swept")
	}
	if _, ok := cs.states["subscribed"]; !ok {
		t.Fatal("subscribed state swept despite idle time")
	}
	if _, ok := cs.states["trigger"]; !ok {
		t.Fatal("fresh state missing after sweep")
	}
}

// eventsFragment reads the first complete SSE event from url (5s
// deadline) and returns everything read.
func eventsFragment(t *testing.T, url string) string {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get events: %v", err)
	}
	defer resp.Body.Close()

	lines := make(chan string, 64)
	go func() {
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()

	var seen strings.Builder
	timeout := time.After(5 * time.Second)
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("events stream closed; got:\n%s", seen.String())
			}
			seen.WriteString(line)
			seen.WriteString("\n")
			if line == "" && seen.Len() > 0 {
				return seen.String()
			}
		case <-timeout:
			t.Fatalf("timed out waiting for events fragment; got:\n%s", seen.String())
		}
	}
}

func getBody(t *testing.T, url string) string {
	t.Helper()

	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("get %s: %v", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get %s: status %d", url, resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", url, err)
	}

	return string(body)
}

func wsURL(httpURL, client string) string {
	return "ws" + strings.TrimPrefix(httpURL, "http") + "/ws?client=" + client
}

// readUntilText reads frames until a transcription containing want arrives
// (5s deadline), returning its text. Binary frames are skipped.
func readUntilText(t *testing.T, conn *websocket.Conn, want string) string {
	t.Helper()

	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set deadline: %v", err)
	}

	for i := 0; i < 32; i++ {
		msgType, payload, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read: %v (waiting for %q)", err, want)
		}
		if msgType != websocket.TextMessage {
			continue
		}

		var msg struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(payload, &msg) != nil {
			continue
		}
		if strings.Contains(msg.Text, want) {
			return msg.Text
		}
	}

	t.Fatalf("no transcription containing %q in 32 frames", want)

	return ""
}
