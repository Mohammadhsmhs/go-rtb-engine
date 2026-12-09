package events

import (
	"sync"
	"sync/atomic"
	"time"
)

// Event represents an asynchronous auction outcome event for downstream streaming.
type Event struct {
	Type       string    `json:"type"`
	RequestID  string    `json:"request_id"`
	BidID      string    `json:"bid_id,omitempty"`
	Partner    string    `json:"partner,omitempty"`
	CampaignID string    `json:"campaign_id,omitempty"`
	Price      float64   `json:"price,omitempty"`
	Timestamp  time.Time `json:"timestamp"`
}

// Publisher defines a non-blocking event sink (swappable for Kafka in production).
type Publisher interface {
	Publish(ev Event) bool
	Close()
	Dropped() int64
}

// ChannelPublisher uses a bounded buffered channel with select/default backpressure.
type ChannelPublisher struct {
	ch        chan Event
	wg        sync.WaitGroup
	once      sync.Once
	dropped   atomic.Int64
	processed atomic.Int64
	handler   func(Event)
}

// NewChannelPublisher allocates a buffered channel and starts a single drain worker.
func NewChannelPublisher(bufSize int, handler func(Event)) *ChannelPublisher {
	if bufSize <= 0 {
		bufSize = 1024
	}
	if handler == nil {
		handler = func(Event) {}
	}
	p := &ChannelPublisher{
		ch:      make(chan Event, bufSize),
		handler: handler,
	}
	p.wg.Add(1)
	go p.worker()
	return p
}

func (p *ChannelPublisher) worker() {
	defer p.wg.Done()
	for ev := range p.ch {
		p.handler(ev)
		p.processed.Add(1)
	}
}

// Publish enqueues an event without blocking; drops and counts when the buffer is full.
func (p *ChannelPublisher) Publish(ev Event) bool {
	select {
	case p.ch <- ev:
		return true
	default:
		p.dropped.Add(1)
		return false
	}
}

// Close closes the event channel and blocks until all buffered events are drained.
func (p *ChannelPublisher) Close() {
	p.once.Do(func() {
		close(p.ch)
		p.wg.Wait()
	})
}

// Dropped returns the number of events dropped due to backpressure.
func (p *ChannelPublisher) Dropped() int64 {
	return p.dropped.Load()
}

// Processed returns the number of events consumed by the worker.
func (p *ChannelPublisher) Processed() int64 {
	return p.processed.Load()
}
