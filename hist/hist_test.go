package hist

import (
	"testing"
)

func TestHistoryAddFinalSegmentsMergePerRole(t *testing.T) {
	h := NewHistory()
	h.Add("user", "what's the", true)
	h.Add("user", "what's the weather?", true)
	h.Add("user", "What's the weather?", false)
	h.Add("model", "It is 21 degrees.", false)

	got := h.Snapshot()
	if len(got) != 2 {
		t.Fatalf("entries = %d, want 2: %+v", len(got), got)
	}
	if got[0].Text != "What's the weather?" || got[0].Interim {
		t.Fatalf("first entry = %+v, want closed final user text", got[0])
	}
	if got[1].Role != "model" || got[1].Text != "It is 21 degrees." {
		t.Fatalf("second entry = %+v, want final model text", got[1])
	}
}

func TestHistoryFinalSegmentsMergeConsecutiveSameRole(t *testing.T) {
	h := NewHistory()
	h.Add("model", "I'm your", false)
	h.Add("model", "virtual assistant,", false)
	h.Add("model", "here to help.", false)
	h.Add("user", "What's the weather", false)
	h.Add("user", " in New York?", false)
	h.Add("model", "It is 21 degrees", false)
	h.Add("model", ", according to my sensor.", false)

	got := h.Snapshot()
	want := []TranscriptEntry{
		{Role: "model", Text: "I'm your virtual assistant, here to help."},
		{Role: "user", Text: "What's the weather in New York?"},
		{Role: "model", Text: "It is 21 degrees, according to my sensor."},
	}
	if len(got) != len(want) {
		t.Fatalf("entries = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestHistoryInterimIsTrackedSeparately(t *testing.T) {
	h := NewHistory()
	h.Add("model", "Done.", false)
	h.Add("user", "wea", true)
	h.Add("user", "weather?", true)

	got := h.Snapshot()
	if len(got) != 2 || !got[1].Interim || got[1].Text != "weather?" {
		t.Fatalf("snapshot with pending = %+v, want model final + interim user", got)
	}
	if got[0].Text != "Done." {
		t.Fatalf("final entry altered by interim: %+v", got[0])
	}

	h.Add("user", "Weather?", false)

	got = h.Snapshot()
	if len(got) != 2 || got[1].Text != "Weather?" || got[1].Interim {
		t.Fatalf("snapshot after final = %+v, want closed user entry", got)
	}
}

func TestHistoryRoleSwitchCommitsInterim(t *testing.T) {
	h := NewHistory()
	h.Add("user", "hel", true)
	h.Add("model", "Hi there.", false)

	got := h.Snapshot()
	want := []TranscriptEntry{
		{Role: "user", Text: "hel"},
		{Role: "model", Text: "Hi there."},
	}
	if len(got) != len(want) {
		t.Fatalf("entries = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestHistoryClear(t *testing.T) {
	h := NewHistory()
	h.Add("model", "Hello.", false)
	h.Add("user", "partial", true)

	h.Clear()

	if got := h.Snapshot(); len(got) != 0 {
		t.Fatalf("snapshot after clear = %+v, want empty", got)
	}

	h.Add("model", "Fresh start.", false)
	if got := h.Snapshot(); len(got) != 1 || got[0].Text != "Fresh start." {
		t.Fatalf("snapshot after clear+add = %+v, want one fresh entry", got)
	}
}

func TestJoinSegments(t *testing.T) {
	tests := []struct {
		name string
		prev string
		next string
		want string
	}{
		{"next empty", "hello", "", "hello"},
		{"prev empty", "", "world", "world"},
		{"both empty", "", "", ""},
		{"space join", "hello", "world", "hello world"},
		{"punctuation no space", "hello", ".", "hello."},
		{"punctuation join", "hello", "?world", "hello?world"},
		{"comma join", "hello", ", world", "hello, world"},
		{"trim spaces", "hello", "  world", "hello world"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := joinSegments(tt.prev, tt.next); got != tt.want {
				t.Errorf("joinSegments(%q, %q) = %q, want %q", tt.prev, tt.next, got, tt.want)
			}
		})
	}
}
