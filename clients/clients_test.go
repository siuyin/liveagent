package clients

import (
	"testing"
	"time"
)

func TestClientSessionsNew(t *testing.T) {
	cs := NewClientSessions()
	if cs == nil {
		t.Fatal("NewClientSessions returned nil")
	}
	if _, ok := cs.State("nonexistent"); ok {
		t.Fatal("State(\"nonexistent\") = true, want false")
	}
}

func TestClientSessionsForIDCreatesState(t *testing.T) {
	cs := NewClientSessions()
	state := cs.ForID("client-a")
	if state == nil {
		t.Fatal("ForID returned nil")
	}
	if state.Hist == nil {
		t.Fatal("state.Hist = nil, want non-nil")
	}
	if state.Bcast == nil {
		t.Fatal("state.Bcast = nil, want non-nil")
	}
	if state.LastSeen.IsZero() {
		t.Fatal("state.LastSeen = zero, want non-zero")
	}

	got, ok := cs.State("client-a")
	if !ok {
		t.Fatal("State(\"client-a\") = false, want true")
	}
	if got != state {
		t.Fatal("State returned different state than ForID")
	}
}

func TestClientSessionsForIDReusesExistingState(t *testing.T) {
	cs := NewClientSessions()
	first := cs.ForID("client-a")
	second := cs.ForID("client-a")
	if first != second {
		t.Fatal("ForID returned different states for same id")
	}
}

func TestClientSessionsAddSubRemoveSub(t *testing.T) {
	cs := NewClientSessions()
	state := cs.ForID("client-a")

	cs.AddSub(state)
	if state.Subs != 1 {
		t.Fatalf("Subs = %d, want 1 after AddSub", state.Subs)
	}

	cs.AddSub(state)
	if state.Subs != 2 {
		t.Fatalf("Subs = %d, want 2 after second AddSub", state.Subs)
	}

	cs.RemoveSub(state)
	if state.Subs != 1 {
		t.Fatalf("Subs = %d, want 1 after RemoveSub", state.Subs)
	}

	cs.RemoveSub(state)
	cs.RemoveSub(state) // should not go negative
	if state.Subs != 0 {
		t.Fatalf("Subs = %d, want 0 after multiple RemoveSub", state.Subs)
	}
}

func TestClientSessionsSweepIdleUnsubscribedRemoved(t *testing.T) {
	cs := NewClientSessions()

	stale := cs.ForID("stale")
	stale.LastSeen = time.Now().Add(-10 * time.Minute)

	subscribed := cs.ForID("subscribed")
	cs.AddSub(subscribed)
	subscribed.LastSeen = time.Now().Add(-10 * time.Minute)

	cs.ForID("trigger") // sweeps stale; subscribed is exempt, trigger is fresh

	if _, ok := cs.State("stale"); ok {
		t.Fatal("idle unsubscribed state was not swept")
	}
	if _, ok := cs.State("subscribed"); !ok {
		t.Fatal("subscribed state swept despite idle time")
	}
	if _, ok := cs.State("trigger"); !ok {
		t.Fatal("fresh state missing after sweep")
	}
}

func TestClientSessionsSweepIdleUnsubscribedOnlySweepsIdle(t *testing.T) {
	cs := NewClientSessions()

	// Subscribed client idle for a long time should not be swept.
	subscribed := cs.ForID("subscribed")
	cs.AddSub(subscribed)
	subscribed.LastSeen = time.Now().Add(-time.Hour)

	cs.ForID("fresh")

	if _, ok := cs.State("subscribed"); !ok {
		t.Fatal("subscribed idle state was swept despite having subscribers")
	}
	if _, ok := cs.State("fresh"); !ok {
		t.Fatal("fresh state missing after sweep")
	}
}

func TestClientStateFields(t *testing.T) {
	cs := NewClientSessions()
	state := cs.ForID("client-a")

	if state.Hist == nil {
		t.Fatal("state.Hist = nil")
	}
	if state.Bcast == nil {
		t.Fatal("state.Bcast = nil")
	}
	if state.Subs != 0 {
		t.Fatalf("Subs = %d, want 0 for new state", state.Subs)
	}

	// Verify hist works.
	state.Hist.Add("user", "hello", false)
	if got := state.Hist.Snapshot(); len(got) != 1 || got[0].Text != "hello" {
		t.Fatalf("hist snapshot = %+v, want one user entry", got)
	}

	// Verify broadcast works.
	ch, unsub := state.Bcast.Subscribe()
	defer unsub()
	state.Bcast.Publish(state.Hist.Snapshot())
	select {
	case entries := <-ch:
		if len(entries) != 1 || entries[0].Text != "hello" {
			t.Errorf("broadcast entries = %+v, want one entry with 'hello'", entries)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for broadcast")
	}
}
