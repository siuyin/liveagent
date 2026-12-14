package wsframe

import (
	"encoding/json"
	"testing"
)

func TestTranscriptionFrameOutputTranscription(t *testing.T) {
	data, err := TranscriptionFrame("model", "Hello, world!", false)
	if err != nil {
		t.Fatalf("TranscriptionFrame: %v", err)
	}

	var msg struct {
		Type    string `json:"type"`
		Role    string `json:"role"`
		Text    string `json:"text"`
		Interim bool   `json:"interim"`
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if msg.Type != "output_transcription" {
		t.Errorf("type = %q, want output_transcription", msg.Type)
	}
	if msg.Role != "model" {
		t.Errorf("role = %q, want model", msg.Role)
	}
	if msg.Text != "Hello, world!" {
		t.Errorf("text = %q, want Hello, world!", msg.Text)
	}
	if msg.Interim {
		t.Errorf("interim = true, want false")
	}
}

func TestTranscriptionFrameInputTranscription(t *testing.T) {
	data, err := TranscriptionFrame("user", "What's the weather?", false)
	if err != nil {
		t.Fatalf("TranscriptionFrame: %v", err)
	}

	var msg struct {
		Type    string `json:"type"`
		Role    string `json:"role"`
		Text    string `json:"text"`
		Interim bool   `json:"interim"`
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if msg.Type != "input_transcription" {
		t.Errorf("type = %q, want input_transcription", msg.Type)
	}
	if msg.Role != "user" {
		t.Errorf("role = %q, want user", msg.Role)
	}
	if msg.Text != "What's the weather?" {
		t.Errorf("text = %q, want What's the weather?", msg.Text)
	}
	if msg.Interim {
		t.Errorf("interim = true, want false")
	}
}

func TestTranscriptionFrameInterim(t *testing.T) {
	data, err := TranscriptionFrame("user", "wea", true)
	if err != nil {
		t.Fatalf("TranscriptionFrame: %v", err)
	}

	var msg struct {
		Type    string `json:"type"`
		Role    string `json:"role"`
		Text    string `json:"text"`
		Interim bool   `json:"interim"`
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if msg.Interim != true {
		t.Errorf("interim = false, want true")
	}
}

func TestTranscriptionFrameEmptyText(t *testing.T) {
	data, err := TranscriptionFrame("user", "", false)
	if err != nil {
		t.Fatalf("TranscriptionFrame: %v", err)
	}

	var msg struct {
		Type    string `json:"type"`
		Role    string `json:"role"`
		Text    string `json:"text"`
		Interim bool   `json:"interim"`
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if msg.Text != "" {
		t.Errorf("text = %q, want empty", msg.Text)
	}
}
