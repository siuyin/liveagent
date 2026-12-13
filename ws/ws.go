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
	"time"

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
//   - text frames out: {"type":"idle_timeout","remaining_ms":...} from
//     the bridge every 5 seconds while the session's idle timeout is
//     enabled (see cfg.Config.IdleTimeout), so pages can log or display
//     the countdown in the browser console/UI
//
// The session is created with sess.Connect (honoring
// Config.FakeSelected), Run in its own goroutine, and closed when the WebSocket
// closes. Handlers are invoked from the Run goroutine; write to conn only
// from them (or guard writes yourself elsewhere).
//
// When the session's idle timeout (see cfg.Config.IdleTimeout) expires or
// Run otherwise ends, the browser connection is closed from the server
// side. An idle expiry uses close code 1000 with reason "idle timeout".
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
	handlers = wrapIdleRemaining(handlers, conn)

	go func() {
		err := s.Run(ctx, handlers)
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("[ws] run ended: %v", err)
		}

		// Run is done (model disconnect, idle timeout, ...): close the
		// browser socket so pumpFrames unblocks instead of forwarding
		// into a dead session. WriteControl and Close are safe to call
		// concurrently with ReadMessage; no handler writes remain,
		// since they only run from Run.
		if errors.Is(err, sess.ErrIdleTimeout) {
			_ = conn.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseNormalClosure, "idle timeout"),
				time.Now().Add(time.Second))
		}
		_ = conn.Close()
		cancel()
	}()

	pumpFrames(conn, s)
}

// wrapIdleRemaining chains the application's OnIdleRemaining (if any)
// with a bridge write of an {"type":"idle_timeout",...} frame. The
// callback runs on the session's Run goroutine — the same goroutine that
// invokes the application's other handlers — so the extra write stays
// serialized with theirs (gorilla allows one concurrent writer).
func wrapIdleRemaining(handlers sess.Handlers, conn *websocket.Conn) sess.Handlers {
	app := handlers.OnIdleRemaining
	handlers.OnIdleRemaining = func(remaining time.Duration) {
		if app != nil {
			app(remaining)
		}

		writeIdleFrame(conn, remaining)
	}

	return handlers
}

// writeIdleFrame sends one idle-countdown frame to the browser.
func writeIdleFrame(conn *websocket.Conn, remaining time.Duration) {
	data, err := json.Marshal(map[string]any{
		"type":          "idle_timeout",
		"remaining_ms":  remaining.Milliseconds(),
		"remaining":     remaining.String(),
		"remaining_sec": remaining.Seconds(),
	})
	if err != nil {
		return
	}

	_ = conn.WriteMessage(websocket.TextMessage, data)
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
