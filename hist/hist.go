// Package hist manages per-client transcript history with coalescing:
// consecutive same-role final segments merge into one entry, and interim
// text is held separately until its final segment arrives.
package hist

import (
	"strings"
	"sync"
)

// TranscriptEntry is one rendered transcript line.
type TranscriptEntry struct {
	Role    string
	Text    string
	Interim bool
}

// History holds one client's transcript: transcriptions append here and the
// full history is re-rendered on each update.
type History struct {
	mu      sync.Mutex
	entries []TranscriptEntry
	pending *TranscriptEntry
}

// NewHistory returns an empty history.
func NewHistory() *History {
	return &History{}
}

// Add records one transcription segment.
func (h *History) Add(role, text string, interim bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if interim {
		h.addInterim(role, text)
		return
	}

	h.addFinal(role, text)
}

// addInterim replaces the pending interim text for role, committing any
// pending text from the other role first. Caller must hold h.mu.
func (h *History) addInterim(role, text string) {
	if h.pending != nil && h.pending.Role != role {
		h.commitPending()
	}
	if h.pending == nil {
		h.pending = &TranscriptEntry{Role: role, Text: text, Interim: true}
		return
	}

	h.pending.Text = text
}

// addFinal commits one final segment: it closes any pending interim for
// the same role (the final wording supersedes the interim draft) and
// merges into the last entry when that entry has the same role.
// Caller must hold h.mu.
func (h *History) addFinal(role, text string) {
	if h.pending != nil && h.pending.Role == role {
		h.pending = nil
	}
	if h.pending != nil {
		h.commitPending()
	}

	h.appendFinal(role, text)
}

// commitPending moves the pending interim entry into the completed
// entries. Caller must hold h.mu.
func (h *History) commitPending() {
	h.appendFinal(h.pending.Role, h.pending.Text)
	h.pending = nil
}

// appendFinal merges a completed segment into the last entry when it has
// the same role, otherwise starts a new entry. Caller must hold h.mu.
func (h *History) appendFinal(role, text string) {
	last := len(h.entries) - 1
	if last >= 0 && h.entries[last].Role == role {
		h.entries[last].Text = joinSegments(h.entries[last].Text, text)
		return
	}

	h.entries = append(h.entries, TranscriptEntry{Role: role, Text: strings.TrimSpace(text)})
}

// joinSegments joins two consecutive transcript segments with a single
// space, unless the next segment starts with punctuation.
func joinSegments(prev, next string) string {
	next = strings.TrimSpace(next)
	if next == "" {
		return prev
	}
	if strings.TrimSpace(prev) == "" {
		return next
	}
	if strings.ContainsRune(",.!?;:%)\"'", rune(next[0])) {
		return prev + next
	}

	return prev + " " + next
}

// Snapshot returns a defensive copy of entries including any pending
// interim draft.
func (h *History) Snapshot() []TranscriptEntry {
	h.mu.Lock()
	defer h.mu.Unlock()

	out := make([]TranscriptEntry, len(h.entries))
	copy(out, h.entries)
	if h.pending != nil {
		out = append(out, *h.pending)
	}

	return out
}

// Clear drops every entry and any pending interim text.
func (h *History) Clear() {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.entries = nil
	h.pending = nil
}
