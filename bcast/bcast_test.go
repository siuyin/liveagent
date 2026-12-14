package bcast

import (
	"testing"
	"time"

	"github.com/siuyin/liveagent/hist"
)

func TestBroadcasterPublishDeliversToAllSubscribers(t *testing.T) {
	h := hist.NewHistory()
	h.Add("user", "hello", false)

	b := NewBroadcaster(h)
	ch1, unsub1 := b.Subscribe()
	defer unsub1()
	ch2, unsub2 := b.Subscribe()
	defer unsub2()

	b.Publish(h.Snapshot())

	select {
	case entries := <-ch1:
		if len(entries) != 1 || entries[0].Text != "hello" {
			t.Errorf("ch1 entries = %+v, want one entry with 'hello'", entries)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for publish on ch1")
	}
	select {
	case entries := <-ch2:
		if len(entries) != 1 || entries[0].Text != "hello" {
			t.Errorf("ch2 entries = %+v, want one entry with 'hello'", entries)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for publish on ch2")
	}
}

func TestBroadcasterPublishDropsSlowSubscriber(t *testing.T) {
	h := hist.NewHistory()
	h.Add("user", "hello", false)

	b := NewBroadcaster(h)
	ch, unsub := b.Subscribe()
	defer unsub()

	// Fill the subscriber's buffer completely (buffer size is 8).
	for i := 0; i < 8; i++ {
		b.Publish(h.Snapshot())
	}

	// Publish a new message - it should be dropped because buffer is full.
	h2 := hist.NewHistory()
	h2.Add("user", "urgent", false)
	b.Publish(h2.Snapshot())

	// Read all 8 buffered items - none should be the dropped "urgent" message.
	for i := 0; i < 8; i++ {
		select {
		case entries := <-ch:
			for _, e := range entries {
				if e.Text == "urgent" {
					t.Errorf("dropped message was delivered: %+v", entries)
				}
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for published message")
		}
	}

	// Channel should now be empty.
	select {
	case entries := <-ch:
		t.Errorf("channel not empty after draining: %+v", entries)
	case <-time.After(100 * time.Millisecond):
		// expected - channel is empty
	}
}

func TestBroadcasterSubscribeAndUnsubscribe(t *testing.T) {
	h := hist.NewHistory()
	h.Add("user", "hello", false)
	b := NewBroadcaster(h)

	ch, unsub := b.Subscribe()

	// Publish before unsubscribing - should receive.
	b.Publish(h.Snapshot())
	select {
	case entries := <-ch:
		if len(entries) != 1 || entries[0].Text != "hello" {
			t.Errorf("entries = %+v, want one entry with 'hello'", entries)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for publish before unsubscribe")
	}

	unsub()

	// Publish after unsubscribing - should not receive.
	b.Publish(h.Snapshot())
	select {
	case <-ch:
		t.Fatal("received publish after unsubscribe")
	case <-time.After(200 * time.Millisecond):
		// expected - no delivery
	}
}

func TestBroadcasterPublishEmptyHistory(t *testing.T) {
	h := hist.NewHistory()
	b := NewBroadcaster(h)
	ch, unsub := b.Subscribe()
	defer unsub()

	b.Publish(h.Snapshot())

	select {
	case entries := <-ch:
		if len(entries) != 0 {
			t.Errorf("entries = %d, want 0 for empty history", len(entries))
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for publish on ch")
	}
}
