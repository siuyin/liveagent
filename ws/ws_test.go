package ws

import (
	"encoding/json"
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
