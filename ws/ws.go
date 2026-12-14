// Package ws bridges a browser WebSocket to a sess Live session:
// binary PCM audio and {"text": ...} frames in, model audio and
// transcription frames out (via sess.Handlers callbacks).
package ws

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/gorilla/websocket"

	"github.com/siuyin/liveagent/cfg"
	"github.com/siuyin/liveagent/reg"
	"github.com/siuyin/liveagent/sess"
)

// Options configures Handler.
type Options struct {
	// Config and Registry are used to Connect a session per WebSocket.
	Config   cfg.Config
	Registry *reg.Reg

	// Handlers builds the session callbacks for one connection (it
	// typically captures conn to write audio/transcription frames);
	// r is the upgrade request, for per-connection routing state.
	// Nil means no callbacks.
	Handlers func(r *http.Request, conn *websocket.Conn) sess.Handlers

	// Upgrader overrides the default websocket.Upgrader
	// (CheckOrigin always true). Optional.
	Upgrader *websocket.Upgrader
}

// Handler returns an HTTP handler that bridges a browser WebSocket to a
// Live session:
//
//   - binary frames in: PCM audio (cfg.DefaultAudioMIMEType), forwarded as-is
//   - text frames in: JSON {"text": "..."} forwarded as a user text turn
//   - binary frames out: model audio (via Handlers.OnAudio)
//   - text frames out: whatever Handlers.OnTranscription writes;
//     applications commonly send
//     {"type":"input_transcription"|"output_transcription","text":...,"interim":bool}
//
// The session is created with sess.Connect (honoring
// Config.FakeSelected), Run in its own goroutine, and closed when the WebSocket
// closes. Handlers are invoked from the Run goroutine; write to conn only
// from them (or guard writes yourself elsewhere).
//
// When Run ends, the browser connection is closed from the server side.
func Handler(opts Options) http.Handler {
	upgrader := upgraderOrDefault(opts.Upgrader)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveWS(w, r, upgrader, opts)
	})
}

func upgraderOrDefault(upgrader *websocket.Upgrader) *websocket.Upgrader {
	if upgrader != nil {
		return upgrader
	}

	return &websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}
}

func serveWS(w http.ResponseWriter, r *http.Request, upgrader *websocket.Upgrader, opts Options) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[ws] websocket upgrade: %v", err)
		return
	}
	defer conn.Close()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	s, err := sess.Connect(ctx, opts.Config, opts.Registry)
	if err != nil {
		log.Printf("[ws] connect: %v", err)
		return
	}
	defer s.Close()

	var handlers sess.Handlers
	if opts.Handlers != nil {
		handlers = opts.Handlers(r, conn)
	}

	go func() {
		err := s.Run(ctx, handlers)
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("[ws] run ended: %v", err)
		}

		// Run is done (model disconnect, ...): close the
		// browser socket so pumpFrames unblocks instead of forwarding
		// into a dead session. Close is safe to call concurrently
		// with ReadMessage; no handler writes remain, since they
		// only run from Run.
		_ = conn.Close()
		cancel()
	}()

	pumpFrames(conn, s)
}

// pumpFrames forwards browser frames to the session until the connection
// closes: binary frames as audio, {"text": ...} frames as text turns.
func pumpFrames(conn *websocket.Conn, s *sess.Session) {
	for {
		msgType, payload, err := conn.ReadMessage()
		if err != nil {
			log.Printf("[ws] read: %v", err)
			return
		}

		switch msgType {
		case websocket.BinaryMessage:
			if err := s.SendAudio(payload); err != nil {
				log.Printf("[ws] send audio: %v", err)
			}
		case websocket.TextMessage:
			forwardText(s, payload)
		}
	}
}

func forwardText(s *sess.Session, payload []byte) {
	var msg struct {
		Text string `json:"text"`
	}

	if json.Unmarshal(payload, &msg) != nil || msg.Text == "" {
		return
	}

	if err := s.SendText(msg.Text); err != nil {
		log.Printf("[ws] send text: %v", err)
	}
}
