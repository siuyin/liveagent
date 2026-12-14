package cfg

import (
	"testing"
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
