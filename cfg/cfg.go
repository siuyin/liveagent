// Package cfg configures a Gemini Live voice-agent session: model, voice,
// system instruction, tool declarations, and environment-variable handling
// (including selecting the scripted fake session; see the fake package).
// The sess package consumes a cfg.Config via sess.Connect, dispatching
// model tool calls to handlers registered in the reg package.
//
//	reg := reg.New(reg.Tool{
//	    Name: "get_weather",
//	    Handler: func(args map[string]any) (map[string]any, error) {
//	        return map[string]any{"temp_c": 21}, nil
//	    },
//	})
//	conf := cfg.Config{
//	    APIKey:            os.Getenv("GEMINI_API_KEY"),
//	    SystemInstruction: "You are a helpful weather voice assistant.",
//	    Tools:             weatherToolDeclarations,
//	}
//	s, err := sess.Connect(ctx, conf, reg)
//	if err != nil { log.Fatal(err) }
//	defer s.Close()
//	err = s.Run(ctx, sess.Handlers{
//	    OnAudio: func(pcm []byte) { /* play to user */ },
//	    OnTranscription: func(role, text string, interim bool) { /* show text */ },
//	})
package cfg

import (
	"log"
	"os"
	"strings"
	"time"

	"google.golang.org/genai"

	"github.com/siuyin/liveagent/fake"
)

// Default model and voice used when Config leaves them unset.
const (
	DefaultModelName = "gemini-4-live"
	DefaultVoiceName = "Elio"
)

// DefaultIdleTimeout is how long a session may go without user activity
// (text or non-silent voice input) before it is closed, when Config
// leaves IdleTimeout unset. A value <= 0 disables the timeout.
const DefaultIdleTimeout = 2 * time.Minute

// DefaultAudioMIMEType is the PCM format browsers are expected to stream:
// signed 16-bit little-endian samples at 16 kHz.
const DefaultAudioMIMEType = "audio/l16;rate=16000"

// Config configures a Live session. EnvModel, EnvVoice, EnvFake, and
// EnvIdleTimeout name environment variables (application-specific, e.g.
// "MYAPP_LIVE_MODEL") consulted by Resolve/sess.Connect; leave them empty
// to disable env handling.
type Config struct {
	APIKey            string
	ModelName         string
	VoiceName         string
	SystemInstruction string
	Tools             []*genai.Tool

	// IdleTimeout closes the session after this long without user
	// activity (a successful SendText, a non-silent SendAudio chunk, or
	// a user input transcription). Zero means unset (env/default apply);
	// a negative value disables the timeout.
	IdleTimeout time.Duration

	EnvModel string
	EnvVoice string
	// EnvFake, when set to "1" in the environment, selects the scripted
	// fake session (see FakeScript) instead of a real Live connection.
	EnvFake string
	// EnvIdleTimeout names an environment variable holding a Go
	// duration ("30s", "2m", "500ms") overriding IdleTimeout when the
	// latter is unset. "0" disables the timeout; an unparsable value
	// falls back to DefaultIdleTimeout.
	EnvIdleTimeout string
	// EnvContextWindowCompression, when set to "1" in the environment,
	// enables sliding-window context compression for long sessions.
	EnvContextWindowCompression string
	FakeScript                  func() fake.Script
}

// Resolve applies defaults and environment overrides to the model and voice
// names and to IdleTimeout, returning the effective config. Explicit values
// win; otherwise the environment variable named by
// EnvModel/EnvVoice/EnvIdleTimeout wins over the defaults.
func (c Config) Resolve() Config {
	c.ModelName = resolvedName(c.ModelName, c.EnvModel, DefaultModelName)
	c.VoiceName = resolvedName(c.VoiceName, c.EnvVoice, DefaultVoiceName)
	c.IdleTimeout = resolvedIdleTimeout(c.IdleTimeout, c.EnvIdleTimeout)

	return c
}

// resolvedIdleTimeout returns explicit when non-zero, else the duration in
// the env var named by envName when set (an unparsable value falls back to
// the default), else DefaultIdleTimeout.
func resolvedIdleTimeout(explicit time.Duration, envName string) time.Duration {
	if explicit != 0 {
		return explicit
	}

	raw, ok := os.LookupEnv(envName)
	if envName == "" || !ok || strings.TrimSpace(raw) == "" {
		return DefaultIdleTimeout
	}

	d, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil {
		log.Printf("[cfg] invalid IdleTimeout %q in %s: %v (using default %s)", raw, envName, err, DefaultIdleTimeout)

		return DefaultIdleTimeout
	}

	return d
}

// resolvedName returns value if set, else the env var named by envName if
// set, else def.
func resolvedName(value, envName, def string) string {
	if strings.TrimSpace(value) != "" {
		return value
	}

	if env := envValue(envName); env != "" {
		return env
	}

	return def
}

func envValue(name string) string {
	if name == "" {
		return ""
	}

	return strings.TrimSpace(os.Getenv(name))
}

// FakeSelected reports whether the fake session is requested via the
// environment variable named by EnvFake.
func (c Config) FakeSelected() bool {
	return c.EnvFake != "" && strings.TrimSpace(os.Getenv(c.EnvFake)) == "1"
}

// ContextWindowCompressionEnabled reports whether sliding-window context
// compression is enabled via the environment variable named by
// EnvContextWindowCompression.
func (c Config) ContextWindowCompressionEnabled() bool {
	return c.EnvContextWindowCompression != "" && strings.TrimSpace(os.Getenv(c.EnvContextWindowCompression)) == "1"
}
