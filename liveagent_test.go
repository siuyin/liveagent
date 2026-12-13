package liveagent

import (
	"testing"

	"google.golang.org/genai"
)

func TestResolveDefaults(t *testing.T) {
	cfg := Config{
		EnvModel: "LIVEAGENT_TEST_MODEL_UNSET_X",
		EnvVoice: "LIVEAGENT_TEST_VOICE_UNSET_X",
	}.Resolve()

	if cfg.ModelName != DefaultModelName {
		t.Errorf("ModelName = %q, want default %q", cfg.ModelName, DefaultModelName)
	}
	if cfg.VoiceName != DefaultVoiceName {
		t.Errorf("VoiceName = %q, want default %q", cfg.VoiceName, DefaultVoiceName)
	}
}

func TestResolveEnvOverridesDefaults(t *testing.T) {
	t.Setenv("LIVEAGENT_TEST_MODEL_X", "env-model")
	t.Setenv("LIVEAGENT_TEST_VOICE_X", "EnvVoice")

	cfg := Config{
		EnvModel: "LIVEAGENT_TEST_MODEL_X",
		EnvVoice: "LIVEAGENT_TEST_VOICE_X",
	}.Resolve()

	if cfg.ModelName != "env-model" {
		t.Errorf("ModelName = %q, want env-model", cfg.ModelName)
	}
	if cfg.VoiceName != "EnvVoice" {
		t.Errorf("VoiceName = %q, want EnvVoice", cfg.VoiceName)
	}
}

func TestResolveExplicitWinsOverEnv(t *testing.T) {
	t.Setenv("LIVEAGENT_TEST_MODEL_X", "env-model")
	t.Setenv("LIVEAGENT_TEST_VOICE_X", "EnvVoice")

	cfg := Config{
		ModelName: "explicit-model",
		VoiceName: "ExplicitVoice",
		EnvModel:  "LIVEAGENT_TEST_MODEL_X",
		EnvVoice:  "LIVEAGENT_TEST_VOICE_X",
	}.Resolve()

	if cfg.ModelName != "explicit-model" {
		t.Errorf("ModelName = %q, want explicit-model", cfg.ModelName)
	}
	if cfg.VoiceName != "ExplicitVoice" {
		t.Errorf("VoiceName = %q, want ExplicitVoice", cfg.VoiceName)
	}
}

func TestBuildConnectConfig(t *testing.T) {
	tools := []*genai.Tool{{FunctionDeclarations: []*genai.FunctionDeclaration{{Name: "echo"}}}}
	cfg := buildConnectConfig(Config{
		ModelName:         "m",
		VoiceName:         "Elio",
		SystemInstruction: "Be helpful.",
		Tools:             tools,
	})

	if cfg.ContextWindowCompression == nil {
		t.Fatal("ContextWindowCompression = nil, want sliding-window compression")
	}
	if cfg.ContextWindowCompression.SlidingWindow == nil {
		t.Fatal("ContextWindowCompression.SlidingWindow = nil, want sliding window")
	}
	// Server defaults are intentional (target = trigger/2 server-side).
	if cfg.ContextWindowCompression.SlidingWindow.TargetTokens != nil {
		t.Errorf("TargetTokens = %v, want nil (server default)", *cfg.ContextWindowCompression.SlidingWindow.TargetTokens)
	}
	if cfg.ContextWindowCompression.TriggerTokens != nil {
		t.Errorf("TriggerTokens = %v, want nil (server default)", *cfg.ContextWindowCompression.TriggerTokens)
	}
	if len(cfg.ResponseModalities) != 1 || cfg.ResponseModalities[0] != genai.ModalityAudio {
		t.Errorf("ResponseModalities = %v, want [AUDIO]", cfg.ResponseModalities)
	}
	if cfg.SpeechConfig == nil || cfg.SpeechConfig.VoiceConfig == nil ||
		cfg.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig == nil ||
		cfg.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName != "Elio" {
		t.Errorf("SpeechConfig voice = %+v, want Elio", cfg.SpeechConfig)
	}
	if cfg.SystemInstruction == nil || len(cfg.SystemInstruction.Parts) != 1 ||
		cfg.SystemInstruction.Parts[0].Text != "Be helpful." {
		t.Errorf("SystemInstruction = %+v, want one part 'Be helpful.'", cfg.SystemInstruction)
	}
	if len(cfg.Tools) != 1 {
		t.Errorf("Tools = %v, want 1 tool declaration passed through", cfg.Tools)
	}
	if cfg.InputAudioTranscription == nil || cfg.OutputAudioTranscription == nil {
		t.Error("transcription configs = nil, want enabled")
	}
}

func TestBuildConnectConfigNoInstruction(t *testing.T) {
	cfg := buildConnectConfig(Config{ModelName: "m", VoiceName: "Elio"})
	if cfg.SystemInstruction != nil {
		t.Errorf("SystemInstruction = %+v, want nil when empty", cfg.SystemInstruction)
	}
}

func TestFakeSelected(t *testing.T) {
	t.Setenv("LIVEAGENT_TEST_FAKE_X", "1")
	cfg := Config{EnvFake: "LIVEAGENT_TEST_FAKE_X"}
	if !cfg.fakeSelected() {
		t.Error("fakeSelected() = false with env=1, want true")
	}

	t.Setenv("LIVEAGENT_TEST_FAKE_X", "0")
	if cfg.fakeSelected() {
		t.Error("fakeSelected() = true with env=0, want false")
	}

	emptyCfg := Config{}
	if emptyCfg.fakeSelected() {
		t.Error("fakeSelected() = true with no EnvFake, want false")
	}
}
