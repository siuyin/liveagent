// Package liveagent provides a reusable Gemini Live voice-agent session:
// connect to the Live API, stream audio/text in, dispatch model tool calls
// to application-registered handlers (see the registry subpackage), and
// stream audio/transcriptions out via callbacks. The ws subpackage bridges
// a browser WebSocket to a session, and the fake subpackage provides a
// scriptable in-process session for deterministic tests.
//
// A minimal application:
//
//	reg := registry.NewRegistry(registry.Tool{
//	    Name: "get_weather",
//	    Handler: func(args map[string]any) (map[string]any, error) {
//	        return map[string]any{"temp_c": 21}, nil
//	    },
//	})
//	cfg := liveagent.Config{
//	    APIKey:            os.Getenv("GEMINI_API_KEY"),
//	    SystemInstruction: "You are a helpful weather voice assistant.",
//	    Tools:             weatherToolDeclarations,
//	}
//	sess, err := liveagent.Connect(ctx, cfg, reg)
//	if err != nil { log.Fatal(err) }
//	defer sess.Close()
//	err = sess.Run(ctx, liveagent.Handlers{
//	    OnAudio: func(pcm []byte) { /* play to user */ },
//	    OnTranscription: func(role, text string, interim bool) { /* show text */ },
//	})
package liveagent

import (
	"os"
	"strings"

	"google.golang.org/genai"

	"github.com/siuyin/liveagent/fake"
)

// Default model and voice used when Config leaves them unset.
const (
	DefaultModelName = "gemini-4-live"
	DefaultVoiceName = "Elio"
)

// DefaultAudioMIMEType is the PCM format browsers are expected to stream:
// signed 16-bit little-endian samples at 16 kHz.
const DefaultAudioMIMEType = "audio/l16;rate=16000"

// Config configures a Live session. EnvModel, EnvVoice, and EnvFake name
// environment variables (application-specific, e.g. "MYAPP_LIVE_MODEL")
// consulted by Resolve/Connect; leave them empty to disable env handling.
type Config struct {
	APIKey            string
	ModelName         string
	VoiceName         string
	SystemInstruction string
	Tools             []*genai.Tool

	EnvModel string
	EnvVoice string
	// EnvFake, when set to "1" in the environment, selects the scripted
	// fake session (see FakeScript) instead of a real Live connection.
	EnvFake    string
	FakeScript func() fake.Script
}

// Resolve applies defaults and environment overrides to the model and voice
// names, returning the effective config. Explicit values win; otherwise the
// environment variable named by EnvModel/EnvVoice wins over the defaults.
func (c Config) Resolve() Config {
	if strings.TrimSpace(c.ModelName) == "" {
		c.ModelName = DefaultModelName
		if env := envValue(c.EnvModel); env != "" {
			c.ModelName = env
		}
	}

	if strings.TrimSpace(c.VoiceName) == "" {
		c.VoiceName = DefaultVoiceName
		if env := envValue(c.EnvVoice); env != "" {
			c.VoiceName = env
		}
	}

	return c
}

func envValue(name string) string {
	if name == "" {
		return ""
	}

	return strings.TrimSpace(os.Getenv(name))
}

// fakeSelected reports whether the fake session is requested via the
// environment variable named by EnvFake.
func (c Config) fakeSelected() bool {
	return c.EnvFake != "" && strings.TrimSpace(os.Getenv(c.EnvFake)) == "1"
}

// buildConnectConfig assembles the Gemini Live connection config:
// system instruction, audio modality + voice, realtime input with
// automatic activity detection, input/output transcriptions, tool
// declarations, and sliding-window context compression so long sessions
// stay within the model's context window (server-default token budgets).
func buildConnectConfig(c Config) *genai.LiveConnectConfig {
	var systemInstruction *genai.Content
	if c.SystemInstruction != "" {
		systemInstruction = &genai.Content{
			Parts: []*genai.Part{{Text: c.SystemInstruction}},
		}
	}

	return &genai.LiveConnectConfig{
		SystemInstruction: systemInstruction,
		ResponseModalities: []genai.Modality{
			genai.ModalityAudio,
		},
		SpeechConfig: &genai.SpeechConfig{
			VoiceConfig: &genai.VoiceConfig{
				PrebuiltVoiceConfig: &genai.PrebuiltVoiceConfig{
					VoiceName: c.VoiceName,
				},
			},
		},
		RealtimeInputConfig: &genai.RealtimeInputConfig{
			AutomaticActivityDetection: &genai.AutomaticActivityDetection{
				Disabled: false,
			},
			TurnCoverage: genai.TurnCoverageTurnIncludesAllInput,
		},
		InputAudioTranscription:  &genai.AudioTranscriptionConfig{},
		OutputAudioTranscription: &genai.AudioTranscriptionConfig{},
		Tools:                    c.Tools,
		ContextWindowCompression: &genai.ContextWindowCompressionConfig{
			SlidingWindow: &genai.SlidingWindow{},
		},
	}
}
