package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestPageServed(t *testing.T) {
	srv := httptest.NewServer(buildMux())
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatalf("get /: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	for _, want := range []string{"LiveAgent E2E", `id="status"`, `id="textFallback"`, `id="transcript"`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("page does not contain %q", want)
		}
	}
}

func readUntil(t *testing.T, conn *websocket.Conn, wantSub string) {
	t.Helper()

	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set deadline: %v", err)
	}

	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if strings.Contains(string(payload), wantSub) {
			return
		}
	}
}

func TestWebSocketEchoAndToolFlow(t *testing.T) {
	t.Setenv("LIVEAGENT_E2E_FAKE", "1")

	srv := httptest.NewServer(buildMux())
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// Binary frame exercises the audio path (fake ignores content).
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte{0x01, 0x02}); err != nil {
		t.Fatalf("write binary: %v", err)
	}

	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"text":"hello"}`)); err != nil {
		t.Fatalf("write text hello: %v", err)
	}
	readUntil(t, conn, "echo: hello")

	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"text":"ping"}`)); err != nil {
		t.Fatalf("write text ping: %v", err)
	}
	readUntil(t, conn, "got:ping")
}
