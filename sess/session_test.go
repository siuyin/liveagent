package sess

import (
	"context"
	"strings"
	"testing"
	"time"

	"google.golang.org/genai"

	"github.com/siuyin/liveagent/cfg"
	"github.com/siuyin/liveagent/fake"
	"github.com/siuyin/liveagent/reg"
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

	s, err := Connect(context.Background(), fakeConfig(), echoRegistry())
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if s.Config().ModelName != cfg.DefaultModelName {
		t.Errorf("resolved model = %q, want %q", s.Config().ModelName, cfg.DefaultModelName)
	}

	transcripts := make(chan string, 16)
	runErr := make(chan error, 1)
	go func() {
		runErr <- s.Run(context.Background(), Handlers{
			OnTranscription: func(role, text string, interim bool) {
				if role == "model" {
					transcripts <- text
				}
			},
		})
	}()

	if err := s.SendText("ping"); err != nil {
		t.Fatalf("SendText(ping): %v", err)
	}
	waitTranscription(t, transcripts, "got:ping")

	if err := s.SendText("boom"); err != nil {
		t.Fatalf("SendText(boom): %v", err)
	}
	waitTranscription(t, transcripts, "unknown tool")

	if err := s.SendAudio(nil); err != nil {
		t.Errorf("SendAudio(nil) err = %v, want nil", err)
	}
	if err := s.SendAudio([]byte{0x01}); err != nil {
		t.Errorf("SendAudio err = %v, want nil (fake ignores)", err)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := s.Close(); err != nil {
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

	_, err := Connect(context.Background(), cfg.Config{EnvFake: "LIVEAGENT_TEST_FAKE"}, nil)
	if err == nil {
		t.Fatal("Connect err = nil, want error when fake requested without script")
	}
}

func TestBuildConnectConfig(t *testing.T) {
	t.Setenv("LIVEAGENT_TEST_COMPRESSION_X", "1")
	tools := []*genai.Tool{{FunctionDeclarations: []*genai.FunctionDeclaration{{Name: "echo"}}}}
	got := buildConnectConfig(cfg.Config{
		ModelName:                   "m",
		VoiceName:                   "Elio",
		SystemInstruction:           "Be helpful.",
		Tools:                       tools,
		EnvContextWindowCompression: "LIVEAGENT_TEST_COMPRESSION_X",
	})

	if got.ContextWindowCompression == nil {
		t.Fatal("ContextWindowCompression = nil, want sliding-window compression when enabled")
	}
	if got.ContextWindowCompression.SlidingWindow == nil {
		t.Fatal("ContextWindowCompression.SlidingWindow = nil, want sliding window")
	}
	// Server defaults are intentional (target = trigger/2 server-side).
	if got.ContextWindowCompression.SlidingWindow.TargetTokens != nil {
		t.Errorf("TargetTokens = %v, want nil (server default)", *got.ContextWindowCompression.SlidingWindow.TargetTokens)
	}
	if got.ContextWindowCompression.TriggerTokens != nil {
		t.Errorf("TriggerTokens = %v, want nil (server default)", *got.ContextWindowCompression.TriggerTokens)
	}
	if len(got.ResponseModalities) != 1 || got.ResponseModalities[0] != genai.ModalityAudio {
		t.Errorf("ResponseModalities = %v, want [AUDIO]", got.ResponseModalities)
	}
	if got.SpeechConfig == nil || got.SpeechConfig.VoiceConfig == nil ||
		got.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig == nil ||
		got.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName != "Elio" {
		t.Errorf("SpeechConfig voice = %+v, want Elio", got.SpeechConfig)
	}
	if got.SystemInstruction == nil || len(got.SystemInstruction.Parts) != 1 ||
		got.SystemInstruction.Parts[0].Text != "Be helpful." {
		t.Errorf("SystemInstruction = %+v, want one part 'Be helpful.'", got.SystemInstruction)
	}
	if len(got.Tools) != 1 {
		t.Errorf("Tools = %v, want 1 tool declaration passed through", got.Tools)
	}
	if got.InputAudioTranscription == nil || got.OutputAudioTranscription == nil {
		t.Error("transcription configs = nil, want enabled")
	}
}

func TestBuildConnectConfigCompressionOff(t *testing.T) {
	got := buildConnectConfig(cfg.Config{
		ModelName: "m",
		VoiceName: "Elio",
	})
	if got.ContextWindowCompression != nil {
		t.Errorf("ContextWindowCompression = %+v, want nil when compression is off by default", got.ContextWindowCompression)
	}
}

func TestBuildConnectConfigNoInstruction(t *testing.T) {
	got := buildConnectConfig(cfg.Config{ModelName: "m", VoiceName: "Elio"})
	if got.SystemInstruction != nil {
		t.Errorf("SystemInstruction = %+v, want nil when empty", got.SystemInstruction)
	}
}
