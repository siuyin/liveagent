package liveagent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"

	"google.golang.org/genai"

	"github.com/siuyin/liveagent/fake"
	"github.com/siuyin/liveagent/registry"
)

// Compile-time check: fake.FakeSession must satisfy the session connection.
var _ liveConn = (*fake.FakeSession)(nil)

// liveConn is the subset of genai.Session used by Session. The real
// *genai.Session satisfies it; fake.FakeSession implements it for tests.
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
	config    Config
	registry  *registry.Registry
	mu        sync.Mutex
	closeOnce sync.Once
	closeErr  error
}

// Connect opens a Live session for cfg (resolved via Config.Resolve),
// dispatching tool calls to reg (which may be nil if the agent declares no
// tools). When Config.EnvFake selects the fake session, a scripted
// fake.FakeSession is used instead of a network connection;
// Config.FakeScript must be set in that case.
func Connect(ctx context.Context, cfg Config, reg *registry.Registry) (*Session, error) {
	cfg = cfg.Resolve()

	if cfg.fakeSelected() {
		if cfg.FakeScript == nil {
			return nil, fmt.Errorf("liveagent: fake session requested via %s=1 but Config.FakeScript is nil", cfg.EnvFake)
		}

		return &Session{
			conn:     fake.NewFakeSession(cfg.FakeScript()),
			config:   cfg,
			registry: reg,
		}, nil
	}

	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:  cfg.APIKey,
		Backend: genai.BackendGeminiAPI,
	})
	if err != nil {
		return nil, fmt.Errorf("liveagent: create genai client: %w", err)
	}

	conn, err := client.Live.Connect(ctx, cfg.ModelName, buildConnectConfig(cfg))
	if err != nil {
		return nil, fmt.Errorf("liveagent: connect: %w", err)
	}

	return &Session{
		conn:     conn,
		config:   cfg,
		registry: reg,
	}, nil
}

// Config returns the resolved configuration the session was created with.
func (s *Session) Config() Config {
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
// registry and their responses sent back before the next message is read.
func (s *Session) Run(ctx context.Context, h Handlers) error {
	defer func() { _ = s.Close() }()

	for {
		msg, err := s.conn.Receive()
		if err != nil {
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				return nil
			}

			return fmt.Errorf("liveagent: receive: %w", err)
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
	if sc.ModelTurn != nil && h.OnAudio != nil {
		for _, part := range sc.ModelTurn.Parts {
			if part != nil && part.InlineData != nil && len(part.InlineData.Data) > 0 {
				h.OnAudio(part.InlineData.Data)
			}
		}
	}

	if h.OnTranscription == nil {
		return
	}

	if sc.InputTranscription != nil && sc.InputTranscription.Text != "" {
		h.OnTranscription("user", sc.InputTranscription.Text, false)
	}
	if sc.InterimInputTranscription != nil && sc.InterimInputTranscription.Text != "" {
		h.OnTranscription("user", sc.InterimInputTranscription.Text, true)
	}
	if sc.OutputTranscription != nil && sc.OutputTranscription.Text != "" {
		h.OnTranscription("model", sc.OutputTranscription.Text, false)
	}
}

func (s *Session) dispatchToolCall(fc *genai.FunctionCall) {
	log.Printf("[liveagent] tool call: %s args=%v", fc.Name, fc.Args)

	resp, err := s.registry.Dispatch(fc.Name, fc.Args)
	if err != nil {
		log.Printf("[liveagent] tool %s failed: %v", fc.Name, err)
		resp = map[string]any{"error": err.Error()}
	}

	if err := s.sendToolResponse(fc.ID, fc.Name, resp); err != nil {
		log.Printf("[liveagent] send tool response %s: %v", fc.Name, err)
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
		return fmt.Errorf("liveagent: send text: %w", err)
	}

	return nil
}

// SendAudio queues one chunk of user audio (DefaultAudioMIMEType format).
// Empty chunks are ignored.
func (s *Session) SendAudio(pcm []byte) error {
	if len(pcm) == 0 {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	err := s.conn.SendRealtimeInput(genai.LiveRealtimeInput{
		Audio: &genai.Blob{Data: pcm, MIMEType: DefaultAudioMIMEType},
	})
	if err != nil {
		return fmt.Errorf("liveagent: send audio: %w", err)
	}

	return nil
}
