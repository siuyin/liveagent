// Package clients owns per-client transcript state, keyed by the ?client= id
// every page sends on /events, /ws, and /transcript/clear. Browser tabs use
// a sessionStorage id, so devices — and tabs on the same device — never see
// each other's transcripts.
package clients

import (
	"net/http"
	"sync"
	"time"

	"github.com/siuyin/liveagent/bcast"
	"github.com/siuyin/liveagent/hist"
)

// ClientState is one browser tab's transcript world: its history and the
// broadcaster fanning snapshots out to its /events subscribers.
type ClientState struct {
	Hist     *hist.History
	Bcast    *bcast.Broadcaster
	Subs     int
	LastSeen time.Time
}

// ClientSessions owns the per-client transcript states, keyed by the
// ?client= id every page sends on /events, /ws, and /transcript/clear.
// Browser tabs use a sessionStorage id, so devices — and tabs on the same
// device — never see each other's transcripts.
type ClientSessions struct {
	mu     sync.Mutex
	states map[string]*ClientState
}

// NewClientSessions returns an empty ClientSessions.
func NewClientSessions() *ClientSessions {
	return &ClientSessions{states: make(map[string]*ClientState)}
}

// ClientID extracts the ?client= routing id from r ("" when absent).
func ClientID(r *http.Request) string {
	return r.URL.Query().Get("client")
}

// ForID returns the client's state, creating it on first use and touching
// its last-seen time. Idle unsubscribed states are swept first.
func (cs *ClientSessions) ForID(id string) *ClientState {
	cs.mu.Lock()
	defer cs.mu.Unlock()

	cs.sweepLocked(time.Now())

	state, ok := cs.states[id]
	if !ok {
		h := hist.NewHistory()
		state = &ClientState{Hist: h, Bcast: bcast.NewBroadcaster(h)}
		cs.states[id] = state
	}

	state.LastSeen = time.Now()
	return state
}

// AddSub records one more /events subscriber for the client.
func (cs *ClientSessions) AddSub(state *ClientState) {
	cs.mu.Lock()
	defer cs.mu.Unlock()

	state.Subs++
	state.LastSeen = time.Now()
}

// RemoveSub records a departed /events subscriber for the client.
func (cs *ClientSessions) RemoveSub(state *ClientState) {
	cs.mu.Lock()
	defer cs.mu.Unlock()

	state.Subs--
	if state.Subs < 0 {
		state.Subs = 0
	}

	state.LastSeen = time.Now()
}

// State returns the client state for id, or nil if not present.
func (cs *ClientSessions) State(id string) (*ClientState, bool) {
	cs.mu.Lock()
	defer cs.mu.Unlock()

	state, ok := cs.states[id]
	return state, ok
}

// sweepLocked deletes states with no subscribers idle longer than
// clientIdleTimeout. Caller must hold cs.mu.
func (cs *ClientSessions) sweepLocked(now time.Time) {
	for id, state := range cs.states {
		if state.Subs == 0 && now.Sub(state.LastSeen) > clientIdleTimeout {
			delete(cs.states, id)
		}
	}
}

// clientIdleTimeout is how long a client state with no /events
// subscribers survives before ClientSessions.ForID sweeps it. An open
// page holds an SSE subscription for its whole lifetime, so live tabs
// are never swept; only closed tabs age out.
const clientIdleTimeout = 5 * time.Minute
