package fake

import (
	"context"
	"testing"
	"time"

	"google.golang.org/genai"
)

func fakeSendText(t *testing.T, f *FakeSession, text string) {
	t.Helper()

	err := f.SendClientContent(genai.LiveClientContentInput{
		Turns: []*genai.Content{genai.NewContentFromText(text, genai.RoleUser)},
	})
	if err != nil {
		t.Fatalf("SendClientContent(%q): %v", text, err)
	}
}

func fakeRecv(t *testing.T, f *FakeSession) *genai.LiveServerMessage {
	t.Helper()

	type result struct {
		msg *genai.LiveServerMessage
		err error
	}
	ch := make(chan result, 1)
	go func() {
		msg, err := f.Receive()
		ch <- result{msg: msg, err: err}
	}()

	select {
	case r := <-ch:
		if r.err != nil {
			t.Fatalf("Receive: %v", r.err)
		}

		return r.msg
	case <-time.After(2 * time.Second):
		t.Fatal("Receive timed out")

		return nil
	}
}

func TestFakeSessionScriptTextAndTool(t *testing.T) {
	f := NewFakeSession(Script{
		OnText: func(e Emitter, text string) {
			if text == "ping" {
				e.ToolCall("echo", map[string]any{"text": "ping"})
				return
			}
			e.Text("hello: " + text)
		},
		OnToolResponse: func(e Emitter, name string, resp map[string]any) {
			e.Text("got " + name + ":" + resp["echoed"].(string))
		},
	})
	defer f.Close()

	fakeSendText(t, f, "world")
	msg := fakeRecv(t, f)
	if msg.ServerContent == nil || msg.ServerContent.OutputTranscription == nil ||
		msg.ServerContent.OutputTranscription.Text != "hello: world" {
		t.Fatalf("msg = %+v, want text 'hello: world'", msg)
	}

	fakeSendText(t, f, "ping")
	msg = fakeRecv(t, f)
	if msg.ToolCall == nil || len(msg.ToolCall.FunctionCalls) != 1 {
		t.Fatalf("msg = %+v, want one tool call", msg)
	}
	fc := msg.ToolCall.FunctionCalls[0]
	if fc.Name != "echo" || fc.Args["text"] != "ping" || fc.ID == "" {
		t.Fatalf("tool call = %+v, want echo/ping with id", fc)
	}

	err := f.SendToolResponse(genai.LiveToolResponseInput{
		FunctionResponses: []*genai.FunctionResponse{
			{ID: fc.ID, Name: fc.Name, Response: map[string]any{"echoed": "ping"}},
		},
	})
	if err != nil {
		t.Fatalf("SendToolResponse: %v", err)
	}

	msg = fakeRecv(t, f)
	if msg.ServerContent.OutputTranscription.Text != "got echo:ping" {
		t.Fatalf("tool response text = %q, want 'got echo:ping'", msg.ServerContent.OutputTranscription.Text)
	}
}

func TestFakeSessionDefaultEchoesText(t *testing.T) {
	f := NewFakeSession(Script{})
	defer f.Close()

	fakeSendText(t, f, "same back")
	msg := fakeRecv(t, f)
	if msg.ServerContent.OutputTranscription.Text != "same back" {
		t.Errorf("echo = %q, want input echoed", msg.ServerContent.OutputTranscription.Text)
	}
}

func TestFakeSessionCloseUnblocksReceive(t *testing.T) {
	f := NewFakeSession(Script{})
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	_, err := f.Receive()
	if err != context.Canceled {
		t.Fatalf("Receive after Close err = %v, want context.Canceled", err)
	}

	// Sends after close are no-ops, not panics/errors.
	fakeSendText(t, f, "ignored")
	f.Text("ignored too")
}

func TestFakeSessionSendAudioIgnored(t *testing.T) {
	f := NewFakeSession(Script{})
	defer f.Close()

	if err := f.SendRealtimeInput(genai.LiveRealtimeInput{Audio: &genai.Blob{Data: []byte{1, 2}}}); err != nil {
		t.Fatalf("SendRealtimeInput: %v", err)
	}
}
