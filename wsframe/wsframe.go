// Package wsframe provides WebSocket message framing utilities for voice
// agent sessions: audio frames and transcription JSON frames.
package wsframe

import (
	"encoding/json"
	"log"

	"github.com/gorilla/websocket"
)

// WriteAudio sends PCM audio as a binary WebSocket frame.
func WriteAudio(conn *websocket.Conn, pcm []byte) {
	if err := conn.WriteMessage(websocket.BinaryMessage, pcm); err != nil {
		log.Printf("[wslive] write audio: %v", err)
	}
}

// WriteTranscription sends one transcription as a JSON text frame.
func WriteTranscription(conn *websocket.Conn, role, text string, interim bool) {
	data, err := TranscriptionFrame(role, text, interim)
	if err != nil {
		log.Printf("[wslive] marshal transcription: %v", err)
		return
	}

	if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
		log.Printf("[wslive] write transcription: %v", err)
	}
}

// TranscriptionFrame encodes one transcription as the JSON text frame:
// {"type":"input_transcription"|"output_transcription","role":...,"text":...,"interim":...}.
func TranscriptionFrame(role, text string, interim bool) ([]byte, error) {
	typ := "output_transcription"
	if role == "user" {
		typ = "input_transcription"
	}

	return json.Marshal(map[string]any{
		"type":    typ,
		"role":    role,
		"text":    text,
		"interim": interim,
	})
}
