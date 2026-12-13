package ws

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/siuyin/liveagent/cfg"
	"github.com/siuyin/liveagent/fake"
	"github.com/siuyin/liveagent/reg"
	"github.com/siuyin/liveagent/sess"
)

func echoScript() fake.Script {
	return fake.Script{
		OnText: func(e fake.Emitter, text string) {
			if text == "ping" {
				e.ToolCall("echo", map[string]any{"text": "ping"})
				return
			}
			e.Text("echo: " + text)
		},
		OnToolResponse: func(e fake.Emitter, name string, resp map[string]any) {
			if msg, ok := resp["echoed"].(string); ok {
				e.Text("got:" + msg)
				return
			}
			e.Text("unexpected response")
		},
	}
}

func echoRegistry() *reg.Reg {
	return reg.New(reg.Tool{
		Name: "echo",
		Handler: func(args map[string]any) (map[string]any, error) {
			return map[string]any{"echoed": args["text"]}, nil
		},
	})
}

func fakeConfig() cfg.Config {
	return cfg.Config{
		EnvFake:    "LIVEAGENT_TEST_FAKE",
		FakeScript: func() fake.Script { return echoScript() },
	}
}

// dialIdle starts a test server whose sessions use the given idle timeout
// and dials a WebSocket client to it.
func dialIdle(t *testing.T, timeout time.Duration) *websocket.Conn {
	t.Helper()

	t.Setenv("LIVEAGENT_TEST_FAKE", "1")

	conf := fakeConfig()
	conf.IdleTimeout = timeout

	srv := httptest.NewServer(Handler(Options{
		Config:   conf,
		Registry: echoRegistry(),
		Handlers: func(r *http.Request, conn *websocket.Conn) sess.Handlers {
			return sess.Handlers{
				OnTranscription: func(role, text string, interim bool) {
					data, err := json.Marshal(map[string]any{"type": "output_transcription", "text": text})
					if err != nil {
						return
					}
					_ = conn.WriteMessage(websocket.TextMessage, data)
				},
			}
		},
	}))
	t.Cleanup(srv.Close)

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set deadline: %v", err)
	}

	return conn
}

// readIdleClose reads until the server closes the connection and returns
// the close error.
func readIdleClose(t *testing.T, conn *websocket.Conn) *websocket.CloseError {
	t.Helper()

	for {
		_, _, err := conn.ReadMessage()
		if err != nil {
			var closeErr *websocket.CloseError
			if !errors.As(err, &closeErr) {
				t.Fatalf("read err = %v, want websocket close", err)
			}

			return closeErr
		}
	}
}

func assertIdleClose(t *testing.T, conn *websocket.Conn) {
	t.Helper()

	closeErr := readIdleClose(t, conn)
	if closeErr.Code != websocket.CloseNormalClosure || closeErr.Text != "idle timeout" {
		t.Errorf("close = %d %q, want %d %q", closeErr.Code, closeErr.Text, websocket.CloseNormalClosure, "idle timeout")
	}
}

func TestHandlerFakeToolFlow(t *testing.T) {
	t.Setenv("LIVEAGENT_TEST_FAKE", "1")

	srv := httptest.NewServer(Handler(Options{
		Config:   fakeConfig(),
		Registry: echoRegistry(),
		Handlers: func(r *http.Request, conn *websocket.Conn) sess.Handlers {
			return sess.Handlers{
				OnTranscription: func(role, text string, interim bool) {
					typ := "output_transcription"
					if role == "user" {
						typ = "input_transcription"
					}
					data, err := json.Marshal(map[string]any{
						"type":    typ,
						"text":    text,
						"interim": interim,
					})
					if err != nil {
						t.Errorf("marshal transcription: %v", err)
						return
					}

					if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
						t.Errorf("write transcription: %v", err)
					}
				},
			}
		},
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// Binary frame exercises the audio path (fake ignores content).
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte{0x01, 0x02}); err != nil {
		t.Fatalf("write binary: %v", err)
	}

	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"text":"ping"}`)); err != nil {
		t.Fatalf("write text: %v", err)
	}

	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set deadline: %v", err)
	}
	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if strings.Contains(string(payload), "got:ping") {
			return
		}
	}
}

func TestHandlerIdleTimeoutClosesConnection(t *testing.T) {
	conn := dialIdle(t, 200*time.Millisecond)

	assertIdleClose(t, conn)
}

func TestHandlerSendsIdleTimeoutFrames(t *testing.T) {
	t.Setenv("LIVEAGENT_TEST_FAKE", "1")

	conf := fakeConfig()
	conf.IdleTimeout = 400 * time.Millisecond

	appTicks := make(chan time.Duration, 4)
	srv := httptest.NewServer(Handler(Options{
		Config:   conf,
		Registry: echoRegistry(),
		Handlers: func(r *http.Request, conn *websocket.Conn) sess.Handlers {
			return sess.Handlers{
				OnIdleRemaining: func(remaining time.Duration) { appTicks <- remaining },
			}
		},
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set deadline: %v", err)
	}

	// The bridge forwards a countdown frame to the browser...
	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read idle frame: %v", err)
		}
		if strings.Contains(string(payload), `"type":"idle_timeout"`) {
			if !strings.Contains(string(payload), `"remaining_ms":`) {
				t.Errorf("idle frame = %s, want remaining_ms field", payload)
			}
			break
		}
	}

	// ...and still invokes the application's own OnIdleRemaining.
	select {
	case <-appTicks:
	case <-time.After(5 * time.Second):
		t.Fatal("application OnIdleRemaining was not invoked")
	}

	// The session then expires and the server closes the connection.
	assertIdleClose(t, conn)
}

func TestHandlerIdleTimeoutResetByText(t *testing.T) {
	conn := dialIdle(t, 250*time.Millisecond)

	// Text frames every 80ms keep the session alive well past 250ms.
	for range 6 {
		if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"text":"ping"}`)); err != nil {
			t.Fatalf("write text: %v", err)
		}
		time.Sleep(80 * time.Millisecond)
	}

	// Still connected: a final ping is answered.
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"text":"ping"}`)); err != nil {
		t.Fatalf("write final text (connection should still be open): %v", err)
	}
	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read echo (connection should still be open): %v", err)
		}
		if strings.Contains(string(payload), "got:ping") {
			break
		}
	}

	// Once activity stops, the server closes the connection.
	assertIdleClose(t, conn)
}

func TestHandlerIdleTimeoutResetByAudio(t *testing.T) {
	tests := []struct {
		name    string
		payload []byte
		alive   bool
	}{
		{name: "non-silent audio resets", payload: []byte{0xff, 0x7f}, alive: true},
		{name: "silent audio does not reset", payload: []byte{0x00, 0x00}, alive: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := dialIdle(t, 250*time.Millisecond)

			for range 6 {
				err := conn.WriteMessage(websocket.BinaryMessage, tt.payload)
				if err != nil {
					if !tt.alive {
						break
					}
					t.Fatalf("write audio: %v", err)
				}
				time.Sleep(80 * time.Millisecond)
			}

			if tt.alive {
				if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"text":"ping"}`)); err != nil {
					t.Fatalf("write text (connection should still be open): %v", err)
				}
				for {
					_, payload, err := conn.ReadMessage()
					if err != nil {
						t.Fatalf("read echo (connection should still be open): %v", err)
					}
					if strings.Contains(string(payload), "got:ping") {
						break
					}
				}
			}

			assertIdleClose(t, conn)
		})
	}
}

func TestHandlerRejectsNonWebSocket(t *testing.T) {
	t.Setenv("LIVEAGENT_TEST_FAKE", "1")

	srv := httptest.NewServer(Handler(Options{Config: fakeConfig()}))
	defer srv.Close()

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 for non-websocket request", resp.StatusCode)
	}
}
