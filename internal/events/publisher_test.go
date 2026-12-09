package events

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestChannelPublisherBackpressureAndDrain(t *testing.T) {
	gate := make(chan struct{})
	var handled atomic.Int64

	pub := NewChannelPublisher(2, func(Event) {
		<-gate
		handled.Add(1)
	})

	// First event may enter the worker and block on gate; fill buffer + overflow.
	time.Sleep(10 * time.Millisecond)
	accepted := 0
	for range 10 {
		if pub.Publish(Event{Type: "bid", RequestID: "req"}) {
			accepted++
		}
	}
	if pub.Dropped() == 0 || accepted == 0 {
		t.Fatalf("expected both accepted and dropped events, accepted=%d dropped=%d", accepted, pub.Dropped())
	}

	close(gate)
	pub.Close()
	pub.Close() // Verify idempotent Close.

	if got := pub.Processed(); got != int64(accepted) {
		t.Fatalf("processed = %d, want %d", got, accepted)
	}
	if got := handled.Load(); got != int64(accepted) {
		t.Fatalf("handled = %d, want %d", got, accepted)
	}
}
