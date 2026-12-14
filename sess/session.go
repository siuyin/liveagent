// Package sess provides a reusable Gemini Live voice-agent session:
// connect to the Live API, stream audio/text in, dispatch model tool calls
// to application-registered handlers (see the reg package), and stream
// audio/transcriptions out via callbacks. The ws package bridges a browser
// WebSocket to a session, and the fake package provides a scriptable
// in-process session for deterministic tests. Sessions are configured with
// a cfg.Config (see the cfg package).
package sess

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/genai"

	"github.com/siuyin/liveagent/cfg"
	"github.com/siuyin/liveagent/fake"
	"github.com/siuyin/liveagent/reg"
)

// ErrIdleTimeout is returned by Session.Run when the session was closed
// because no user activity (text, non-silent voice audio, or a user input
// transcription) arrived within cfg.Config.IdleTimeout. Test for it with
// errors.Is.
var ErrIdleTimeout = errors.New("sess: idle timeout")

// Voice-activity gate for the idle timer, adaptive to the session's own
// background noise. A chunk counts as voice only when its RMS level is at
// least idleAbsMinRMS, at least idleNoiseRatio times the tracked noise
// floor, and at least idleSpeechFraction percent of its samples reach
// idleSpeechSample in magnitude. Fixed thresholds alone false-triggered
// on real background noise (a loud fan/room can clear any fixed RMS
// level), and browser mic capture streams silence continuously, so
// neither may reset the timer; the noise floor instead learns the steady
// background level (see Session.isSpeech). The gate can afford to be
// strict: real speech also resets the timer via the model's user input
// transcription (see handleServerContent).
const (
	idleAbsMinRMS      = 1000.0 // ~-30 dBFS RMS absolute minimum
	idleNoiseRatio     = 2.0    // RMS must reach this multiple of the noise floor
	idleSpeechSample   = 1024   // ~-30 dBFS per-sample magnitude
	idleSpeechFraction = 10     // percent of samples that must reach idleSpeechSample
	idleRefSamples     = 128.0  // reference chunk size (8ms at 16kHz) for floor adaptation rates
)

// maxIdleTickInterval bounds how often Run reports the remaining idle
// time via Handlers.OnIdleRemaining. Short timeouts tick more often
// (timeout/4) so the countdown stays meaningful.
const maxIdleTickInterval = 5 * time.Second

// Compile-time check: fake.Session must satisfy the session connection.
var _ liveConn = (*fake.Session)(nil)

// liveConn is the subset of genai.Session used by Session. The real
// *genai.Session satisfies it; fake.Session implements it for tests.
type liveConn interface {
	Receive() (*genai.LiveServerMessage, error)
	SendClientContent(input genai.LiveClientContentInput) error
	SendRealtimeInput(input genai.LiveRealtimeInput) error
	SendToolResponse(input genai.LiveToolResponseInput) error
	Close() error
}

// Handlers receives events from the model. Callbacks run on the goroutine
// calling Session.Run, sequentially, in receive order; they must not block
// indefinitely. Any callback may be nil.
type Handlers struct {
	// OnAudio receives one chunk of model audio (PCM16 mono).
	OnAudio func(pcm []byte)
	// OnTranscription receives transcript text. role is "user" or "model";
	// interim marks partial user input.
	OnTranscription func(role, text string, interim bool)
	// OnIdleRemaining, when the session has a positive idle timeout,
	// is called every 5 seconds (more often for timeouts under 20s)
	// with the time remaining before the idle timeout closes the
	// session. It resets upward on user activity, like the timer.
	OnIdleRemaining func(remaining time.Duration)
}

// Session is a live conversation with the model. All sends are serialized
// with an internal mutex and are safe for concurrent use with Run.
//
// When the resolved Config.IdleTimeout is positive, a watchdog closes the
// session after that long without user activity (successful SendText,
// non-silent SendAudio, or a user input transcription); Run then returns
// ErrIdleTimeout.
type Session struct {
	conn      liveConn
	config    cfg.Config
	tools     *reg.Reg
	mu        sync.Mutex
	closeOnce sync.Once
	closeErr  error

	idleTimeout time.Duration
	idleTick    time.Duration
	idleDone    chan struct{}
	idleOnce    sync.Once
	activity    chan struct{}
	expired     atomic.Bool
	// lastActivity is the UnixNano time of the last user activity (or
	// session creation); it backs IdleRemaining.
	lastActivity atomic.Int64
	// noiseFloor is the adaptive background-noise RMS estimate backing
	// the speech gate (see isSpeech); guarded by noiseMu.
	noiseMu    sync.Mutex
	noiseFloor float64
	// lastModelOutput accumulates text emitted via OutputTranscription so
	// we can detect when the API echoes the model's complete response back
	// through InputTranscription (which would otherwise be mislabeled "user").
	lastModelOutput string
}

// Connect opens a Live session for c (resolved via Config.Resolve),
// dispatching tool calls to r (which may be nil if the agent declares no
// tools). When Config.EnvFake selects the fake session, a scripted
// fake.Session is used instead of a network connection;
// Config.FakeScript must be set in that case.
func Connect(ctx context.Context, c cfg.Config, r *reg.Reg) (*Session, error) {
	c = c.Resolve()

	if c.FakeSelected() {
		if c.FakeScript == nil {
			return nil, fmt.Errorf("sess: fake session requested via %s=1 but Config.FakeScript is nil", c.EnvFake)
		}

		return newSession(fake.New(c.FakeScript()), c, r), nil
	}

	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:  c.APIKey,
		Backend: genai.BackendGeminiAPI,
	})
	if err != nil {
		return nil, fmt.Errorf("sess: create genai client: %w", err)
	}

	conn, err := client.Live.Connect(ctx, c.ModelName, buildConnectConfig(c))
	if err != nil {
		return nil, fmt.Errorf("sess: connect: %w", err)
	}

	return newSession(conn, c, r), nil
}

func newSession(conn liveConn, c cfg.Config, r *reg.Reg) *Session {
	s := &Session{
		conn:        conn,
		config:      c,
		tools:       r,
		idleTimeout: c.IdleTimeout,
		idleDone:    make(chan struct{}),
		activity:    make(chan struct{}, 1),
	}
	s.lastActivity.Store(time.Now().UnixNano())
	if s.idleTimeout > 0 {
		s.idleTick = min(maxIdleTickInterval, s.idleTimeout/4)
		if s.idleTick <= 0 {
			s.idleTick = time.Millisecond
		}
		go s.watchIdle()
	}

	return s
}

// watchIdle owns the idle timer: activity resets it, expiry closes the
// session. It is the only goroutine touching the timer, and sends on
// activity are coalesced (buffered 1, non-blocking), so bursty audio
// frames cannot block senders or flood the watchdog.
func (s *Session) watchIdle() {
	timer := time.NewTimer(s.idleTimeout)
	defer timer.Stop()

	for {
		select {
		case <-s.idleDone:
			return
		case <-timer.C:
			s.expired.Store(true)
			log.Printf("[sess] idle timeout after %s: closing session", s.idleTimeout)
			_ = s.Close()

			return
		case <-s.activity:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(s.idleTimeout)
		}
	}
}

// touch records user activity for the idle watchdog. It never blocks, so
// it is safe to call with s.mu held.
func (s *Session) touch() {
	if s.idleTimeout <= 0 {
		return
	}

	s.lastActivity.Store(time.Now().UnixNano())

	select {
	case s.activity <- struct{}{}:
	default:
	}
}

// IdleRemaining reports the time left before the idle watchdog closes
// the session, based on the most recent user activity. The second
// result is false when the idle timeout is disabled. The result is
// approximate (to the millisecond, and clamped at zero as expiry
// approaches) and safe for concurrent use.
func (s *Session) IdleRemaining() (time.Duration, bool) {
	if s.idleTimeout <= 0 {
		return 0, false
	}

	remaining := s.idleTimeout - time.Duration(time.Now().UnixNano()-s.lastActivity.Load())
	if remaining < 0 {
		remaining = 0
	}

	return remaining, true
}

// stopIdle signals the watchdog to exit. Safe to call more than once.
func (s *Session) stopIdle() {
	s.idleOnce.Do(func() { close(s.idleDone) })
}

// Config returns the resolved configuration the session was created with.
func (s *Session) Config() cfg.Config {
	return s.config
}

// Close closes the underlying Live connection. It is safe to call more
// than once; Run also closes the connection when it returns. Close stops
// the idle watchdog.
func (s *Session) Close() error {
	s.stopIdle()
	s.closeOnce.Do(func() { s.closeErr = s.conn.Close() })

	return s.closeErr
}

// Run receives model messages until the connection ends or ctx is done.
// Receive runs on a helper goroutine whose results are forwarded to this
// loop in order, so the loop can also tick Handlers.OnIdleRemaining every
// few seconds while blocked waiting for the model; all handlers still run
// sequentially on the Run goroutine. Tool calls are dispatched
// synchronously via the reg and their responses sent back before the next
// message is handled. If the session was closed by the idle watchdog, Run
// returns ErrIdleTimeout.
func (s *Session) Run(ctx context.Context, h Handlers) error {
	defer func() { _ = s.Close() }()

	type recvResult struct {
		msg *genai.LiveServerMessage
		err error
	}

	recvCh := make(chan recvResult)
	runDone := make(chan struct{})
	defer close(runDone)

	go func() {
		for {
			msg, err := s.conn.Receive()

			select {
			case recvCh <- recvResult{msg: msg, err: err}:
			case <-runDone:
				return
			}

			if err != nil {
				return
			}
		}
	}()

	var tickC <-chan time.Time
	if h.OnIdleRemaining != nil && s.idleTimeout > 0 {
		ticker := time.NewTicker(s.idleTick)
		defer ticker.Stop()
		tickC = ticker.C
	}

	for {
		select {
		case <-ctx.Done():
			if s.expired.Load() {
				return ErrIdleTimeout
			}

			return nil
		case <-tickC:
			if remaining, ok := s.IdleRemaining(); ok {
				h.OnIdleRemaining(remaining)
			}
		case res := <-recvCh:
			if res.err != nil {
				if s.expired.Load() {
					return ErrIdleTimeout
				}

				if errors.Is(res.err, context.Canceled) || ctx.Err() != nil {
					return nil
				}

				return fmt.Errorf("sess: receive: %w", res.err)
			}

			s.handleMessage(res.msg, h)
		}
	}
}

func (s *Session) handleMessage(msg *genai.LiveServerMessage, h Handlers) {
	if msg.ServerContent != nil {
		s.handleServerContent(msg.ServerContent, h)
	}

	if msg.ToolCall != nil {
		for _, fc := range msg.ToolCall.FunctionCalls {
			s.dispatchToolCall(fc)
		}
	}
}

func (s *Session) handleServerContent(sc *genai.LiveServerContent, h Handlers) {
	emitAudio(sc, h)

	if hasText(sc.InputTranscription) || hasText(sc.InterimInputTranscription) {
		s.touch()
	}

	if h.OnTranscription == nil {
		return
	}

	if os.Getenv("LIVEAGENT_DEBUG_TRANSCRIPTION") == "1" {
		log.Printf("[sess] ServerContent: input=%q interim=%q output=%q",
			textOf(sc.InputTranscription),
			textOf(sc.InterimInputTranscription),
			textOf(sc.OutputTranscription))
	}

	// Accumulate model output so we can detect when the API echoes the
	// model's complete response back through InputTranscription.
	if sc.OutputTranscription != nil && sc.OutputTranscription.Text != "" {
		s.lastModelOutput += sc.OutputTranscription.Text
	}

	// If InputTranscription continues the model's own output, relabel it
	// as model output rather than user input. The API sometimes echoes the
	// model's complete response back through InputTranscription as a
	// superset of the accumulated output (prefix match). Without a textual
	// overlap we cannot reliably distinguish model echo from genuine user
	// input, so we treat non-matching input as user.
	if sc.InputTranscription != nil && sc.InputTranscription.Text != "" &&
		s.lastModelOutput != "" &&
		strings.HasPrefix(sc.InputTranscription.Text, s.lastModelOutput) {
		suffix := strings.TrimPrefix(sc.InputTranscription.Text, s.lastModelOutput)
		s.lastModelOutput = sc.InputTranscription.Text
		if suffix != "" {
			emitTranscription(h, &genai.Transcription{Text: suffix}, "model", false)
		}
	} else if sc.InputTranscription != nil && sc.InputTranscription.Text != "" {
		// Genuine user input — reset the model-output accumulator.
		s.lastModelOutput = ""
		emitTranscription(h, sc.InputTranscription, "user", false)
	}

	emitTranscription(h, sc.InterimInputTranscription, "user", true)
	emitTranscription(h, sc.OutputTranscription, "model", false)
}

func hasText(tr *genai.Transcription) bool {
	return tr != nil && tr.Text != ""
}

func textOf(tr *genai.Transcription) string {
	if tr == nil {
		return "<nil>"
	}
	return tr.Text
}

func emitAudio(sc *genai.LiveServerContent, h Handlers) {
	if sc.ModelTurn == nil || h.OnAudio == nil {
		return
	}

	for _, part := range sc.ModelTurn.Parts {
		if part != nil && part.InlineData != nil && len(part.InlineData.Data) > 0 {
			h.OnAudio(part.InlineData.Data)
		}
	}
}

func emitTranscription(h Handlers, tr *genai.Transcription, role string, interim bool) {
	if tr == nil || tr.Text == "" {
		return
	}

	if os.Getenv("LIVEAGENT_DEBUG_TRANSCRIPTION") == "1" {
		log.Printf("[sess] emitTranscription role=%q interim=%v text=%q", role, interim, tr.Text)
	}

	h.OnTranscription(role, tr.Text, interim)
}

func (s *Session) dispatchToolCall(fc *genai.FunctionCall) {
	log.Printf("[sess] tool call: %s args=%v", fc.Name, fc.Args)

	resp, err := s.tools.Dispatch(fc.Name, fc.Args)
	if err != nil {
		log.Printf("[sess] tool %s failed: %v", fc.Name, err)
		resp = map[string]any{"error": err.Error()}
	}

	if err := s.sendToolResponse(fc.ID, fc.Name, resp); err != nil {
		log.Printf("[sess] send tool response %s: %v", fc.Name, err)
	}
}

func (s *Session) sendToolResponse(id, name string, response map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.conn.SendToolResponse(genai.LiveToolResponseInput{
		FunctionResponses: []*genai.FunctionResponse{
			{ID: id, Name: name, Response: response},
		},
	})
}

// SendText sends a user text turn to the model.
func (s *Session) SendText(text string) error {
	turnComplete := true

	s.mu.Lock()
	defer s.mu.Unlock()

	err := s.conn.SendClientContent(genai.LiveClientContentInput{
		Turns:        []*genai.Content{genai.NewContentFromText(text, genai.RoleUser)},
		TurnComplete: &turnComplete,
	})
	if err != nil {
		return fmt.Errorf("sess: send text: %w", err)
	}

	s.touch()

	return nil
}

// SendAudio queues one chunk of user audio (cfg.DefaultAudioMIMEType format).
// Empty chunks are ignored. Only speech-like chunks reset the idle timer:
// microphones stream silence and background noise continuously, and
// neither is voice activity.
func (s *Session) SendAudio(pcm []byte) error {
	if len(pcm) == 0 {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	err := s.conn.SendRealtimeInput(genai.LiveRealtimeInput{
		Audio: &genai.Blob{Data: pcm, MIMEType: cfg.DefaultAudioMIMEType},
	})
	if err != nil {
		return fmt.Errorf("sess: send audio: %w", err)
	}

	if s.isSpeech(pcm) {
		s.touch()
	}

	return nil
}

// isSpeech reports whether pcm (PCM16 little-endian mono) sounds like
// speech rather than silence or background noise. It compares the chunk
// RMS against an adaptive noise floor learned from the session's own
// steady background: the floor rises slowly toward sustained levels (so
// constant fan/room noise, however loud, stops counting once learned)
// and falls quickly during quiet gaps (so speech onsets following a gap
// stand out). Adaptation rates are normalized by chunk duration in
// 128-sample (8ms at 16kHz) reference chunks, so the result does not
// depend on how the caller frames audio. A trailing odd byte is ignored.
func (s *Session) isSpeech(pcm []byte) bool {
	n := int64(len(pcm) / 2)
	if n == 0 {
		return false
	}

	rms, loud := chunkStats(pcm)

	s.noiseMu.Lock()
	defer s.noiseMu.Unlock()

	speech := rms >= idleAbsMinRMS &&
		rms >= idleNoiseRatio*s.noiseFloor &&
		loud*100 >= idleSpeechFraction*n

	units := float64(n) / idleRefSamples
	if rms < s.noiseFloor {
		alpha := 1 - math.Pow(0.5, units)
		s.noiseFloor += (rms - s.noiseFloor) * alpha
	} else {
		alpha := 1 - math.Pow(0.9, units)
		s.noiseFloor += (rms - s.noiseFloor) * alpha
	}

	return speech
}

// chunkStats returns the RMS level and the count of samples at or above
// idleSpeechSample in magnitude for PCM16 little-endian mono audio.
func chunkStats(pcm []byte) (rms float64, loud int64) {
	n := int64(len(pcm) / 2)
	if n == 0 {
		return 0, 0
	}

	var sumSq int64

	for len(pcm) >= 2 {
		sample := int64(int16(binary.LittleEndian.Uint16(pcm)))
		sumSq += sample * sample
		if sample < 0 {
			sample = -sample
		}
		if sample >= idleSpeechSample {
			loud++
		}
		pcm = pcm[2:]
	}

	return math.Sqrt(float64(sumSq) / float64(n)), loud
}

// buildConnectConfig assembles the Gemini Live connection config:
// system instruction, audio modality + voice, realtime input with
// automatic activity detection, input/output transcriptions, tool
// declarations, and optional sliding-window context compression so long sessions
// stay within the model's context window (server-default token budgets).
func buildConnectConfig(c cfg.Config) *genai.LiveConnectConfig {
	conf := &genai.LiveConnectConfig{
		SystemInstruction:        systemInstruction(c.SystemInstruction),
		ResponseModalities:       []genai.Modality{genai.ModalityAudio},
		SpeechConfig:             speechConfig(c.VoiceName),
		RealtimeInputConfig:      realtimeInputConfig(),
		InputAudioTranscription:  &genai.AudioTranscriptionConfig{},
		OutputAudioTranscription: &genai.AudioTranscriptionConfig{},
		Tools:                    c.Tools,
	}

	if c.ContextWindowCompressionEnabled() {
		conf.ContextWindowCompression = &genai.ContextWindowCompressionConfig{
			SlidingWindow: &genai.SlidingWindow{},
		}
	}

	return conf
}

func systemInstruction(text string) *genai.Content {
	if text == "" {
		return nil
	}

	return &genai.Content{
		Parts: []*genai.Part{{Text: text}},
	}
}

func speechConfig(voiceName string) *genai.SpeechConfig {
	return &genai.SpeechConfig{
		VoiceConfig: &genai.VoiceConfig{
			PrebuiltVoiceConfig: &genai.PrebuiltVoiceConfig{
				VoiceName: voiceName,
			},
		},
	}
}

func realtimeInputConfig() *genai.RealtimeInputConfig {
	return &genai.RealtimeInputConfig{
		AutomaticActivityDetection: &genai.AutomaticActivityDetection{
			Disabled: false,
		},
		TurnCoverage: genai.TurnCoverageTurnIncludesAllInput,
	}
}
