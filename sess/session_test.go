package sess

import (
	"context"
	"encoding/binary"
	"errors"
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

func idleConfig(timeout time.Duration) cfg.Config {
	conf := fakeConfig()
	conf.IdleTimeout = timeout

	return conf
}

// pcmSamples encodes int16 samples as PCM16 little-endian bytes.
func pcmSamples(samples ...int16) []byte {
	buf := make([]byte, 2*len(samples))
	for i, sample := range samples {
		binary.LittleEndian.PutUint16(buf[2*i:], uint16(sample))
	}

	return buf
}

// repeatedSamples returns n copies of the given sample pattern.
func repeatedSamples(n int, pattern ...int16) []byte {
	samples := make([]int16, 0, n)
	for len(samples) < n {
		samples = append(samples, pattern...)
	}

	return pcmSamples(samples[:n]...)
}

// startIdleRun connects a fake session with the given idle timeout and
// runs it in a goroutine, returning the session and a channel for Run's
// result.
func startIdleRun(t *testing.T, timeout time.Duration) (*Session, chan error) {
	t.Helper()

	t.Setenv("LIVEAGENT_TEST_FAKE", "1")

	s, err := Connect(context.Background(), idleConfig(timeout), echoRegistry())
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	runErr := make(chan error, 1)
	go func() {
		runErr <- s.Run(context.Background(), Handlers{})
	}()

	return s, runErr
}

func waitRunErr(t *testing.T, runErr <-chan error) error {
	t.Helper()

	select {
	case err := <-runErr:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Run to return")
		return nil
	}
}

func assertRunAlive(t *testing.T, runErr <-chan error) {
	t.Helper()

	select {
	case err := <-runErr:
		t.Fatalf("Run returned early: %v", err)
	default:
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

func TestIdleTimeoutExpiresWithoutActivity(t *testing.T) {
	_, runErr := startIdleRun(t, 150*time.Millisecond)

	if err := waitRunErr(t, runErr); !errors.Is(err, ErrIdleTimeout) {
		t.Errorf("Run err = %v, want ErrIdleTimeout", err)
	}
}

func TestIdleTimeoutResetByText(t *testing.T) {
	s, runErr := startIdleRun(t, 200*time.Millisecond)

	// Keep sending well past one timeout period; each send must reset
	// the timer, so Run stays alive throughout.
	for range 8 {
		assertRunAlive(t, runErr)
		if err := s.SendText("hello"); err != nil {
			t.Fatalf("SendText: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	assertRunAlive(t, runErr)

	if err := waitRunErr(t, runErr); !errors.Is(err, ErrIdleTimeout) {
		t.Errorf("Run err = %v, want ErrIdleTimeout after activity stops", err)
	}
}

func TestIdleTimeoutResetByNonSilentAudio(t *testing.T) {
	s, runErr := startIdleRun(t, 200*time.Millisecond)

	loud := pcmSamples(3000, -3000, 2500, -2500, 3000, -3000)
	for range 8 {
		assertRunAlive(t, runErr)
		if err := s.SendAudio(loud); err != nil {
			t.Fatalf("SendAudio: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	assertRunAlive(t, runErr)

	if err := waitRunErr(t, runErr); !errors.Is(err, ErrIdleTimeout) {
		t.Errorf("Run err = %v, want ErrIdleTimeout after activity stops", err)
	}
}

func TestIdleTimeoutNotResetBySilentAudio(t *testing.T) {
	s, runErr := startIdleRun(t, 200*time.Millisecond)

	silent := []byte{0x00, 0x00, 0x01, 0xff}
	for range 4 {
		if err := s.SendAudio(silent); err != nil {
			t.Fatalf("SendAudio: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	if err := waitRunErr(t, runErr); !errors.Is(err, ErrIdleTimeout) {
		t.Errorf("Run err = %v, want ErrIdleTimeout despite silent audio sends", err)
	}
}

func TestIdleTimeoutNotResetByBackgroundNoise(t *testing.T) {
	s, runErr := startIdleRun(t, 300*time.Millisecond)

	// Loud constant noise (RMS 2000, every sample above the speech
	// sample threshold): a fixed-threshold gate would count every chunk
	// as voice forever. The adaptive floor must learn it within the
	// first chunks, so the session expires at ~300ms after the last
	// counted chunk — long before this 800ms send loop ends.
	noise := repeatedSamples(128, 2000, -2000)
	for range 80 {
		if err := s.SendAudio(noise); err != nil {
			t.Fatalf("SendAudio: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	select {
	case err := <-runErr:
		if !errors.Is(err, ErrIdleTimeout) {
			t.Errorf("Run err = %v, want ErrIdleTimeout despite loud background noise", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("session still alive after 800ms of loud background noise; noise floor not learned")
	}
}

func TestIdleTimeoutDisabled(t *testing.T) {
	s, runErr := startIdleRun(t, -1)

	select {
	case err := <-runErr:
		t.Fatalf("Run returned with idle timeout disabled: %v", err)
	case <-time.After(300 * time.Millisecond):
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := waitRunErr(t, runErr); err != nil {
		t.Errorf("Run err = %v, want nil after Close with timeout disabled", err)
	}
}

func TestIdleRemaining(t *testing.T) {
	s, runErr := startIdleRun(t, 10*time.Second)

	remaining, ok := s.IdleRemaining()
	if !ok {
		t.Fatal("IdleRemaining ok = false, want true with timeout enabled")
	}
	if remaining <= 9*time.Second || remaining > 10*time.Second {
		t.Errorf("IdleRemaining = %v, want in (9s, 10s] right after connect", remaining)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := waitRunErr(t, runErr); err != nil {
		t.Errorf("Run err = %v, want nil after Close", err)
	}

	disabled, _ := startIdleRun(t, -1)
	if remaining, ok := disabled.IdleRemaining(); ok || remaining != 0 {
		t.Errorf("IdleRemaining disabled = (%v, %v), want (0, false)", remaining, ok)
	}
}

func TestRunTicksOnIdleRemaining(t *testing.T) {
	t.Setenv("LIVEAGENT_TEST_FAKE", "1")

	s, err := Connect(context.Background(), idleConfig(400*time.Millisecond), echoRegistry())
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	ticks := make(chan time.Duration, 32)
	runErr := make(chan error, 1)
	go func() {
		runErr <- s.Run(context.Background(), Handlers{
			OnIdleRemaining: func(remaining time.Duration) { ticks <- remaining },
		})
	}()

	nextTick := func() time.Duration {
		t.Helper()

		select {
		case remaining := <-ticks:
			return remaining
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for OnIdleRemaining tick")
			return 0
		}
	}

	first := nextTick()
	if first <= 0 || first > 400*time.Millisecond {
		t.Errorf("first tick remaining = %v, want in (0, 400ms]", first)
	}

	// Activity resets the countdown: the next tick handled after the
	// send reports nearly the full timeout again.
	if err := s.SendText("hello"); err != nil {
		t.Fatalf("SendText: %v", err)
	}
	if after := nextTick(); after < 250*time.Millisecond {
		t.Errorf("tick after SendText = %v, want >= 250ms (countdown reset)", after)
	}

	if err := waitRunErr(t, runErr); !errors.Is(err, ErrIdleTimeout) {
		t.Errorf("Run err = %v, want ErrIdleTimeout after activity stops", err)
	}
}

func TestIsSpeech(t *testing.T) {
	// 95% low-level noise with 5% loud spikes: RMS clears idleMinRMS,
	// but the speech-like fraction gate must reject it.
	spiky := make([]int16, 100)
	for i := range spiky {
		if i%20 == 0 {
			spiky[i] = 4000
		} else {
			spiky[i] = 500
		}
	}

	// One full-scale click among silence.
	click := make([]int16, 128)
	click[64] = 32767

	tests := []struct {
		name string
		pcm  []byte
		want bool
	}{
		{name: "empty", pcm: nil, want: false},
		{name: "zeros", pcm: pcmSamples(0, 0, 0, 0), want: false},
		{name: "constant at old peak threshold", pcm: repeatedSamples(32, 512), want: false},
		{name: "background noise below absolute minimum", pcm: repeatedSamples(32, 800, -800), want: false},
		{name: "constant tone below speech sample", pcm: repeatedSamples(32, 1000), want: false},
		{name: "noise with sparse spikes", pcm: pcmSamples(spiky...), want: false},
		{name: "single click in silence", pcm: pcmSamples(click...), want: false},
		{name: "speech constant", pcm: repeatedSamples(32, 3000), want: true},
		{name: "speech constant negative", pcm: repeatedSamples(32, -3000), want: true},
		{name: "speech burst half loud", pcm: repeatedSamples(32, 3000, 3000, 0, 0), want: true},
		{name: "single loud sample", pcm: pcmSamples(32767), want: true},
		{name: "trailing odd byte ignored", pcm: []byte{0x00, 0x00, 0xff}, want: false},
	}

	for _, tt := range tests {
		// Fresh session per case: the gate is adaptive, so each case
		// starts from an unlearned (zero) noise floor.
		s := &Session{}
		if got := s.isSpeech(tt.pcm); got != tt.want {
			t.Errorf("%s: isSpeech(% x) = %v, want %v", tt.name, tt.pcm, got, tt.want)
		}
	}
}

func TestIsSpeechLearnsBackgroundNoise(t *testing.T) {
	s := &Session{}

	// Loud constant noise: counted at first (floor unlearned), then
	// rejected once the floor adapts to it.
	noise := repeatedSamples(128, 2000, -2000)
	if !s.isSpeech(noise) {
		t.Fatal("first loud-noise chunk = false, want true with unlearned floor")
	}

	learnedAt := -1
	for i := range 200 {
		if !s.isSpeech(noise) {
			learnedAt = i
			break
		}
	}
	if learnedAt < 0 {
		t.Fatal("loud constant noise still counted as speech after 200 chunks")
	}
	if s.isSpeech(noise) {
		t.Error("learned loud noise counted as speech")
	}

	// Speech well above the learned floor still passes...
	speech := repeatedSamples(128, 6000, -6000)
	if !s.isSpeech(speech) {
		t.Error("speech above learned noise floor = false, want true")
	}

	// ...and the noise is still rejected afterwards.
	if s.isSpeech(noise) {
		t.Error("background noise counted as speech after speech chunk")
	}
}
