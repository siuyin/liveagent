// Command server is the e2e harness: it serves a minimal test page at /
// and bridges its WebSocket to a liveagent session at /ws, using the
// scripted fake session when LIVEAGENT_E2E_FAKE=1 (set by the Playwright
// webServer in playwright.config.ts). It exists only to exercise the
// stack end-to-end in a browser; applications should use cmd/01-quick_start
// or ws.Handler directly.
package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"

	"github.com/gorilla/websocket"

	"github.com/siuyin/liveagent/cfg"
	"github.com/siuyin/liveagent/fake"
	"github.com/siuyin/liveagent/reg"
	"github.com/siuyin/liveagent/sess"
	"github.com/siuyin/liveagent/ws"
)

const page = `<!doctype html>
<html>
<head><meta charset="utf-8"><title>LiveAgent E2E</title></head>
<body>
<h1>LiveAgent E2E</h1>
<p id="status">Connecting</p>
<div id="transcript"></div>
<input id="textFallback" type="text" placeholder="Type and press Enter">
<script>
var statusEl = document.getElementById('status');
var transcript = document.getElementById('transcript');
function addEntry(kind, text) {
  var entry = document.createElement('div');
  entry.className = 'transcript-entry who-' + kind;
  var who = document.createElement('span');
  who.className = 'who';
  who.textContent = kind === 'model' ? 'LiveAgent' : 'You';
  var body = document.createElement('span');
  body.className = 'text';
  body.textContent = text;
  entry.appendChild(who);
  entry.appendChild(document.createTextNode(' '));
  entry.appendChild(body);
  transcript.appendChild(entry);
}
var proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
var socket = new WebSocket(proto + '//' + location.host + '/ws');
socket.onopen = function () { statusEl.textContent = 'Connected'; };
socket.onclose = function () { statusEl.textContent = 'Disconnected'; };
socket.onmessage = function (event) {
  if (typeof event.data !== 'string') { return; }
  var msg;
  try { msg = JSON.parse(event.data); } catch (e) { return; }
  if (msg.type === 'input_transcription') { addEntry('input', msg.text); }
  if (msg.type === 'output_transcription') { addEntry('model', msg.text); }
};
document.getElementById('textFallback').addEventListener('keydown', function (event) {
  if (event.key !== 'Enter') { return; }
  var value = event.target.value.trim();
  if (!value) { return; }
  addEntry('input', value);
  socket.send(JSON.stringify({text: value}));
  event.target.value = '';
});
</script>
</body>
</html>
`

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "18080"
	}

	log.Printf("[e2e-server] listening on :%s", port)
	log.Fatal(http.ListenAndServe(":"+port, buildMux()))
}

// buildMux assembles the harness routes: the test page at / and the
// WebSocket bridge at /ws.
func buildMux() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if _, err := w.Write([]byte(page)); err != nil {
			log.Printf("[e2e-server] write page: %v", err)
		}
	})
	mux.Handle("/ws", ws.Handler(ws.Options{
		Config: cfg.Config{
			EnvFake:    "LIVEAGENT_E2E_FAKE",
			FakeScript: func() fake.Script { return echoScript() },
		},
		Registry: echoRegistry(),
		Handlers: func(r *http.Request, conn *websocket.Conn) sess.Handlers {
			return sess.Handlers{
				OnAudio: func(pcm []byte) {
					if err := conn.WriteMessage(websocket.BinaryMessage, pcm); err != nil {
						log.Printf("[e2e-server] write audio: %v", err)
					}
				},
				OnTranscription: func(role, text string, interim bool) {
					typ := "output_transcription"
					if role == "user" {
						typ = "input_transcription"
					}

					data, err := json.Marshal(map[string]any{
						"type":    typ,
						"text":    text,
						"interim": interim,
					})
					if err != nil {
						log.Printf("[e2e-server] marshal transcription: %v", err)
						return
					}

					if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
						log.Printf("[e2e-server] write transcription: %v", err)
					}
				},
			}
		},
	}))

	return mux
}

func echoScript() fake.Script {
	return fake.Script{
		OnText: func(e fake.Emitter, text string) {
			if text == "ping" {
				e.ToolCall("echo", map[string]any{"text": "ping"})
				return
			}
			e.Text("echo: " + text)
		},
		OnToolResponse: func(e fake.Emitter, name string, resp map[string]any) {
			if msg, ok := resp["echoed"].(string); ok {
				e.Text("got:" + msg)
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
