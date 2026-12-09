package campaign

import (
	"sync"
	"sync/atomic"
	"time"
)

// PendingBid tracks an awarded bid awaiting win confirmation before TTL expiry.
type PendingBid struct {
	BidID      string
	CampaignID string
	Price      float64
	ExpiresAt  time.Time
}

// BidCache stores pending bids with periodic background TTL eviction.
type BidCache struct {
	mu      sync.RWMutex
	items   map[string]PendingBid
	ttl     time.Duration
	done    chan struct{}
	wg      sync.WaitGroup
	once    sync.Once
	evicted atomic.Int64
}

// NewBidCache creates a TTL cache and starts a background ticker reaper goroutine.
func NewBidCache(ttl, cleanupInterval time.Duration) *BidCache {
	if cleanupInterval <= 0 {
		cleanupInterval = 5 * time.Second
	}
	c := &BidCache{
		items: make(map[string]PendingBid),
		ttl:   ttl,
		done:  make(chan struct{}),
	}
	c.wg.Add(1)
	go c.reapLoop(cleanupInterval)
	return c
}

func (c *BidCache) reapLoop(interval time.Duration) {
	defer c.wg.Done()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case now := <-ticker.C:
			c.evictExpired(now)
		case <-c.done:
			return
		}
	}
}

func (c *BidCache) evictExpired(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()

	for id, bid := range c.items {
		if !now.Before(bid.ExpiresAt) {
			delete(c.items, id)
			c.evicted.Add(1)
		}
	}
}

// Set stores a pending bid with the configured TTL.
func (c *BidCache) Set(bidID, campaignID string, price float64) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.items[bidID] = PendingBid{
		BidID:      bidID,
		CampaignID: campaignID,
		Price:      price,
		ExpiresAt:  time.Now().Add(c.ttl),
	}
}

// ConfirmWin consumes a non-expired bid once, returning false if missing or expired.
func (c *BidCache) ConfirmWin(bidID string) (PendingBid, bool) {
	now := time.Now()

	c.mu.Lock()
	defer c.mu.Unlock()

	bid, ok := c.items[bidID]
	if !ok {
		return PendingBid{}, false
	}
	delete(c.items, bidID)
	if !now.Before(bid.ExpiresAt) {
		c.evicted.Add(1)
		return PendingBid{}, false
	}
	return bid, true
}

// Len returns the current number of cached pending bids.
func (c *BidCache) Len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.items)
}

// Evicted returns the total number of expired bids evicted.
func (c *BidCache) Evicted() int64 {
	return c.evicted.Load()
}

// Close stops the background TTL reaper and waits for it to exit.
func (c *BidCache) Close() {
	c.once.Do(func() {
		close(c.done)
		c.wg.Wait()
	})
}
