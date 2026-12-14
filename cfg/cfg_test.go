package cfg

import (
	"testing"
	"time"
)

func TestResolveDefaults(t *testing.T) {
	conf := Config{
		EnvModel: "LIVEAGENT_TEST_MODEL_UNSET_X",
		EnvVoice: "LIVEAGENT_TEST_VOICE_UNSET_X",
	}.Resolve()

	if conf.ModelName != DefaultModelName {
		t.Errorf("ModelName = %q, want default %q", conf.ModelName, DefaultModelName)
	}
	if conf.VoiceName != DefaultVoiceName {
		t.Errorf("VoiceName = %q, want default %q", conf.VoiceName, DefaultVoiceName)
	}
}

func TestResolveEnvOverridesDefaults(t *testing.T) {
	t.Setenv("LIVEAGENT_TEST_MODEL_X", "env-model")
	t.Setenv("LIVEAGENT_TEST_VOICE_X", "EnvVoice")

	conf := Config{
		EnvModel: "LIVEAGENT_TEST_MODEL_X",
		EnvVoice: "LIVEAGENT_TEST_VOICE_X",
	}.Resolve()

	if conf.ModelName != "env-model" {
		t.Errorf("ModelName = %q, want env-model", conf.ModelName)
	}
	if conf.VoiceName != "EnvVoice" {
		t.Errorf("VoiceName = %q, want EnvVoice", conf.VoiceName)
	}
}

func TestResolveExplicitWinsOverEnv(t *testing.T) {
	t.Setenv("LIVEAGENT_TEST_MODEL_X", "env-model")
	t.Setenv("LIVEAGENT_TEST_VOICE_X", "EnvVoice")

	conf := Config{
		ModelName: "explicit-model",
		VoiceName: "ExplicitVoice",
		EnvModel:  "LIVEAGENT_TEST_MODEL_X",
		EnvVoice:  "LIVEAGENT_TEST_VOICE_X",
	}.Resolve()

	if conf.ModelName != "explicit-model" {
		t.Errorf("ModelName = %q, want explicit-model", conf.ModelName)
	}
	if conf.VoiceName != "ExplicitVoice" {
		t.Errorf("VoiceName = %q, want ExplicitVoice", conf.VoiceName)
	}
}

func TestResolveIdleTimeout(t *testing.T) {
	tests := []struct {
		name     string
		explicit time.Duration
		env      string // "" means leave the variable unset
		want     time.Duration
		setEnv   bool
	}{
		{name: "default when unset", want: DefaultIdleTimeout},
		{name: "env duration", env: "30s", setEnv: true, want: 30 * time.Second},
		{name: "env milliseconds", env: "500ms", setEnv: true, want: 500 * time.Millisecond},
		{name: "env zero disables", env: "0", setEnv: true, want: 0},
		{name: "explicit wins over env", explicit: time.Minute, env: "30s", setEnv: true, want: time.Minute},
		{name: "explicit negative disables", explicit: -1, env: "30s", setEnv: true, want: -1},
		{name: "explicit zero falls through to env", env: "45s", setEnv: true, want: 45 * time.Second},
		{name: "invalid env falls back to default", env: "bogus", setEnv: true, want: DefaultIdleTimeout},
		{name: "bare number without unit falls back to default", env: "120", setEnv: true, want: DefaultIdleTimeout},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setEnv {
				t.Setenv("LIVEAGENT_TEST_IDLE_X", tt.env)
			}

			conf := Config{
				IdleTimeout:    tt.explicit,
				EnvIdleTimeout: "LIVEAGENT_TEST_IDLE_X",
			}.Resolve()

			if conf.IdleTimeout != tt.want {
				t.Errorf("IdleTimeout = %v, want %v", conf.IdleTimeout, tt.want)
			}
		})
	}
}

func TestResolveIdleTimeoutNoEnvName(t *testing.T) {
	t.Setenv("LIVEAGENT_TEST_IDLE_X", "30s")

	conf := Config{EnvIdleTimeout: ""}.Resolve()
	if conf.IdleTimeout != DefaultIdleTimeout {
		t.Errorf("IdleTimeout = %v, want default %v with no EnvIdleTimeout", conf.IdleTimeout, DefaultIdleTimeout)
	}
}

func TestFakeSelected(t *testing.T) {
	t.Setenv("LIVEAGENT_TEST_FAKE_X", "1")
	conf := Config{EnvFake: "LIVEAGENT_TEST_FAKE_X"}
	if !conf.FakeSelected() {
		t.Error("FakeSelected() = false with env=1, want true")
	}

	t.Setenv("LIVEAGENT_TEST_FAKE_X", "0")
	if conf.FakeSelected() {
		t.Error("FakeSelected() = true with env=0, want false")
	}

	emptyConf := Config{}
	if emptyConf.FakeSelected() {
		t.Error("FakeSelected() = true with no EnvFake, want false")
	}
}

func TestContextWindowCompressionEnabled(t *testing.T) {
	t.Setenv("LIVEAGENT_TEST_COMPRESSION_X", "1")
	conf := Config{EnvContextWindowCompression: "LIVEAGENT_TEST_COMPRESSION_X"}
	if !conf.ContextWindowCompressionEnabled() {
		t.Error("ContextWindowCompressionEnabled() = false with env=1, want true")
	}

	t.Setenv("LIVEAGENT_TEST_COMPRESSION_X", "0")
	if conf.ContextWindowCompressionEnabled() {
		t.Error("ContextWindowCompressionEnabled() = true with env=0, want false")
	}

	emptyConf := Config{}
	if emptyConf.ContextWindowCompressionEnabled() {
		t.Error("ContextWindowCompressionEnabled() = true with no EnvContextWindowCompression, want false")
	}
}
