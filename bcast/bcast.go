// Package bcast fans transcript snapshots out to /events subscribers. Slow
// subscribers drop updates rather than block publishers; the next publish
// re-renders the full history, so a dropped snapshot self-heals.
package bcast

import (
	"net/http"
	"sync"

	"github.com/siuyin/liveagent/hist"
)

// Broadcaster fans transcript snapshots out to /events subscribers.
type Broadcaster struct {
	mu      sync.Mutex
	clients map[chan []hist.TranscriptEntry]struct{}
	hist    *hist.History
}

// NewBroadcaster returns a Broadcaster for the given history.
func NewBroadcaster(hst *hist.History) *Broadcaster {
	return &Broadcaster{
		clients: make(map[chan []hist.TranscriptEntry]struct{}),
		hist:    hst,
	}
}

// Publish sends one snapshot to all registered subscribers. Slow
// subscribers drop updates rather than block publishers.
func (b *Broadcaster) Publish(entries []hist.TranscriptEntry) {
	b.mu.Lock()
	defer b.mu.Unlock()

	for ch := range b.clients {
		select {
		case ch <- entries:
		default:
		}
	}
}

// Subscribe registers a new subscriber channel and returns it along with
// an unsubscribe function.
func (b *Broadcaster) Subscribe() (chan []hist.TranscriptEntry, func()) {
	ch := make(chan []hist.TranscriptEntry, 8)

	b.mu.Lock()
	b.clients[ch] = struct{}{}
	b.mu.Unlock()

	return ch, func() { b.removeClient(ch) }
}

// removeClient drops a subscriber channel. Caller must not hold b.mu.
func (b *Broadcaster) removeClient(ch chan []hist.TranscriptEntry) {
	b.mu.Lock()
	defer b.mu.Unlock()

	delete(b.clients, ch)
}

// SetSSEHeaders prepares the response for a long-lived Server-Sent Events
// stream, disabling HTTP/3 (Chrome ERR_QUIC_PROTOCOL_ERROR) and proxies.
func SetSSEHeaders(w http.ResponseWriter) {
	w.Header().Set("Alt-Svc", "clear")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Content-Type", "text/event-stream")
}
