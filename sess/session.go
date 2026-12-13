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
	"errors"
	"fmt"
	"log"
	"sync"

	"google.golang.org/genai"

	"github.com/siuyin/liveagent/cfg"
	"github.com/siuyin/liveagent/fake"
	"github.com/siuyin/liveagent/reg"
)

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
// indefinitely. Either callback may be nil.
type Handlers struct {
	// OnAudio receives one chunk of model audio (PCM16 mono).
	OnAudio func(pcm []byte)
	// OnTranscription receives transcript text. role is "user" or "model";
	// interim marks partial user input.
	OnTranscription func(role, text string, interim bool)
}

// Session is a live conversation with the model. All sends are serialized
// with an internal mutex and are safe for concurrent use with Run.
type Session struct {
	conn      liveConn
	config    cfg.Config
	tools     *reg.Reg
	mu        sync.Mutex
	closeOnce sync.Once
	closeErr  error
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
	return &Session{
		conn:   conn,
		config: c,
		tools:  r,
	}
}

// Config returns the resolved configuration the session was created with.
func (s *Session) Config() cfg.Config {
	return s.config
}

// Close closes the underlying Live connection. It is safe to call more
// than once; Run also closes the connection when it returns.
func (s *Session) Close() error {
	s.closeOnce.Do(func() { s.closeErr = s.conn.Close() })

	return s.closeErr
}

// Run receives model messages until the connection ends or ctx is done
// (cancellation surfaces as a receive error on the real conn; call Close
// to unblock a fake conn). Tool calls are dispatched synchronously via the
// reg and their responses sent back before the next message is read.
func (s *Session) Run(ctx context.Context, h Handlers) error {
	defer func() { _ = s.Close() }()

	for {
		msg, err := s.conn.Receive()
		if err != nil {
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				return nil
			}

			return fmt.Errorf("sess: receive: %w", err)
		}

		s.handleMessage(msg, h)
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

	if h.OnTranscription == nil {
		return
	}

	emitTranscription(h, sc.InputTranscription, "user", false)
	emitTranscription(h, sc.InterimInputTranscription, "user", true)
	emitTranscription(h, sc.OutputTranscription, "model", false)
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

	return nil
}

// SendAudio queues one chunk of user audio (cfg.DefaultAudioMIMEType format).
// Empty chunks are ignored.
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

	return nil
}

// buildConnectConfig assembles the Gemini Live connection config:
// system instruction, audio modality + voice, realtime input with
// automatic activity detection, input/output transcriptions, tool
// declarations, and sliding-window context compression so long sessions
// stay within the model's context window (server-default token budgets).
func buildConnectConfig(c cfg.Config) *genai.LiveConnectConfig {
	return &genai.LiveConnectConfig{
		SystemInstruction:        systemInstruction(c.SystemInstruction),
		ResponseModalities:       []genai.Modality{genai.ModalityAudio},
		SpeechConfig:             speechConfig(c.VoiceName),
		RealtimeInputConfig:      realtimeInputConfig(),
		InputAudioTranscription:  &genai.AudioTranscriptionConfig{},
		OutputAudioTranscription: &genai.AudioTranscriptionConfig{},
		Tools:                    c.Tools,
		ContextWindowCompression: &genai.ContextWindowCompressionConfig{
			SlidingWindow: &genai.SlidingWindow{},
		},
	}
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
