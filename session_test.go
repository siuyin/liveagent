package liveagent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/siuyin/liveagent/fake"
	"github.com/siuyin/liveagent/registry"
)

// echoScript is a minimal script shared by session tests: "ping" becomes
// an echo tool call whose response is spoken back; anything else is echoed.
func echoScript() fake.Script {
	return fake.Script{
		OnText: func(e fake.Emitter, text string) {
			if text == "ping" {
				e.ToolCall("echo", map[string]any{"text": "ping"})
				return
			}
			if text == "boom" {
				e.ToolCall("missing_tool", map[string]any{})
				return
			}
			e.Text("echo: " + text)
		},
		OnToolResponse: func(e fake.Emitter, name string, resp map[string]any) {
			if msg, ok := resp["echoed"].(string); ok {
				e.Text("got:" + msg)
				return
			}
			if msg, ok := resp["error"].(string); ok {
				e.Text("error:" + msg)
				return
			}
			e.Text("unexpected response")
		},
	}
}

func echoRegistry() *registry.Registry {
	return registry.NewRegistry(registry.Tool{
		Name: "echo",
		Handler: func(args map[string]any) (map[string]any, error) {
			return map[string]any{"echoed": args["text"]}, nil
		},
	})
}

func fakeConfig() Config {
	return Config{
		EnvFake:    "LIVEAGENT_TEST_FAKE",
		FakeScript: func() fake.Script { return echoScript() },
	}
}

func waitTranscription(t *testing.T, ch <-chan string, wantSub string) {
	t.Helper()

	deadline := time.After(5 * time.Second)
	for {
		select {
		case text := <-ch:
			if strings.Contains(text, wantSub) {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for transcription containing %q", wantSub)
		}
	}
}

func TestConnectFakeAndRunToolFlow(t *testing.T) {
	t.Setenv("LIVEAGENT_TEST_FAKE", "1")

	sess, err := Connect(context.Background(), fakeConfig(), echoRegistry())
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if sess.Config().ModelName != DefaultModelName {
		t.Errorf("resolved model = %q, want %q", sess.Config().ModelName, DefaultModelName)
	}

	transcripts := make(chan string, 16)
	runErr := make(chan error, 1)
	go func() {
		runErr <- sess.Run(context.Background(), Handlers{
			OnTranscription: func(role, text string, interim bool) {
				if role == "model" {
					transcripts <- text
				}
			},
		})
	}()

	if err := sess.SendText("ping"); err != nil {
		t.Fatalf("SendText(ping): %v", err)
	}
	waitTranscription(t, transcripts, "got:ping")

	if err := sess.SendText("boom"); err != nil {
		t.Fatalf("SendText(boom): %v", err)
	}
	waitTranscription(t, transcripts, "unknown tool")

	if err := sess.SendAudio(nil); err != nil {
		t.Errorf("SendAudio(nil) err = %v, want nil", err)
	}
	if err := sess.SendAudio([]byte{0x01}); err != nil {
		t.Errorf("SendAudio err = %v, want nil (fake ignores)", err)
	}

	if err := sess.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := sess.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	select {
	case err := <-runErr:
		if err != nil {
			t.Errorf("Run err = %v, want nil after Close", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after Close")
	}
}

func TestConnectFakeWithoutScriptErrors(t *testing.T) {
	t.Setenv("LIVEAGENT_TEST_FAKE", "1")

	_, err := Connect(context.Background(), Config{EnvFake: "LIVEAGENT_TEST_FAKE"}, nil)
	if err == nil {
		t.Fatal("Connect err = nil, want error when fake requested without script")
	}
}
