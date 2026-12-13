// Package ws bridges a browser WebSocket to a liveagent Live session:
// binary PCM audio and {"text": ...} frames in, model audio and
// transcription frames out (via liveagent.Handlers callbacks).
package ws

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/gorilla/websocket"

	"github.com/siuyin/liveagent"
	"github.com/siuyin/liveagent/registry"
)

// Options configures Handler.
type Options struct {
	// Config and Registry are used to Connect a session per WebSocket.
	Config   liveagent.Config
	Registry *registry.Registry

	// Handlers builds the session callbacks for one connection (it
	// typically captures conn to write audio/transcription frames).
	// Nil means no callbacks.
	Handlers func(conn *websocket.Conn) liveagent.Handlers

	// Upgrader overrides the default websocket.Upgrader
	// (CheckOrigin always true). Optional.
	Upgrader *websocket.Upgrader
}

// Handler returns an HTTP handler that bridges a browser WebSocket to a
// Live session:
//
//   - binary frames in: PCM audio (liveagent.DefaultAudioMIMEType), forwarded as-is
//   - text frames in: JSON {"text": "..."} forwarded as a user text turn
//   - binary frames out: model audio (via Handlers.OnAudio)
//   - text frames out: whatever Handlers.OnTranscription writes;
//     applications commonly send
//     {"type":"input_transcription"|"output_transcription","text":...,"interim":bool}
//
// The session is created with liveagent.Connect (honoring
// Config.EnvFake), Run in its own goroutine, and closed when the WebSocket
// closes. Handlers are invoked from the Run goroutine; write to conn only
// from them (or guard writes yourself elsewhere).
func Handler(opts Options) http.Handler {
	upgrader := opts.Upgrader
	if upgrader == nil {
		upgrader = &websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool { return true },
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveWS(w, r, upgrader, opts)
	})
}

func serveWS(w http.ResponseWriter, r *http.Request, upgrader *websocket.Upgrader, opts Options) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[liveagent/ws] websocket upgrade: %v", err)
		return
	}
	defer conn.Close()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	sess, err := liveagent.Connect(ctx, opts.Config, opts.Registry)
	if err != nil {
		log.Printf("[liveagent/ws] connect: %v", err)
		return
	}
	defer sess.Close()

	var handlers liveagent.Handlers
	if opts.Handlers != nil {
		handlers = opts.Handlers(conn)
	}

	go func() {
		if err := sess.Run(ctx, handlers); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("[liveagent/ws] run ended: %v", err)
		}
		cancel()
	}()

	for {
		msgType, payload, err := conn.ReadMessage()
		if err != nil {
			log.Printf("[liveagent/ws] read: %v", err)
			break
		}

		switch msgType {
		case websocket.BinaryMessage:
			if err := sess.SendAudio(payload); err != nil {
				log.Printf("[liveagent/ws] send audio: %v", err)
			}
		case websocket.TextMessage:
			var msg struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(payload, &msg) == nil && msg.Text != "" {
				if err := sess.SendText(msg.Text); err != nil {
					log.Printf("[liveagent/ws] send text: %v", err)
				}
			}
		}
	}
}
