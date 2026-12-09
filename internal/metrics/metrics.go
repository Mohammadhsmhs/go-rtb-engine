package metrics

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var histogramBoundsSec = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.15, 0.2}

// Snapshot holds a point-in-time copy of collected metrics.
type Snapshot struct {
	Requests        map[string]int64
	PartnerTimeouts map[string]int64
	DurationCount   int64
	DurationSumSec  float64
}

// Collector tracks auction counters and latency histograms under a sync.RWMutex.
type Collector struct {
	mu              sync.RWMutex
	requests        map[string]int64
	partnerTimeouts map[string]int64
	bucketCounts    []int64
	durationCount   int64
	durationSumSec  float64
}

// NewCollector initializes a metrics Collector.
func NewCollector() *Collector {
	return &Collector{
		requests:        make(map[string]int64),
		partnerTimeouts: make(map[string]int64),
		bucketCounts:    make([]int64, len(histogramBoundsSec)),
	}
}

// RecordRequest records an auction outcome and its duration.
func (c *Collector) RecordRequest(outcome string, d time.Duration) {
	sec := d.Seconds()

	c.mu.Lock()
	defer c.mu.Unlock()

	c.requests[outcome]++
	c.durationCount++
	c.durationSumSec += sec
	for i, bound := range histogramBoundsSec {
		if sec <= bound {
			c.bucketCounts[i]++
		}
	}
}

// RecordPartnerTimeout increments the timeout count for a demand partner.
func (c *Collector) RecordPartnerTimeout(partner string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.partnerTimeouts[partner]++
}

// Snapshot returns a copy of current counter values.
func (c *Collector) Snapshot() Snapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()

	reqCopy := make(map[string]int64, len(c.requests))
	for k, v := range c.requests {
		reqCopy[k] = v
	}
	toCopy := make(map[string]int64, len(c.partnerTimeouts))
	for k, v := range c.partnerTimeouts {
		toCopy[k] = v
	}
	return Snapshot{
		Requests:        reqCopy,
		PartnerTimeouts: toCopy,
		DurationCount:   c.durationCount,
		DurationSumSec:  c.durationSumSec,
	}
}

// RenderPrometheus formats counters and histogram buckets in Prometheus text format.
func (c *Collector) RenderPrometheus(eventsDropped, cacheEvicted int64, cacheSize int) string {
	c.mu.RLock()
	defer c.mu.RUnlock()

	var b strings.Builder
	b.WriteString("# HELP rtb_requests_total Total RTB requests by outcome.\n")
	b.WriteString("# TYPE rtb_requests_total counter\n")
	for _, k := range sortedKeys(c.requests) {
		fmt.Fprintf(&b, "rtb_requests_total{outcome=%q} %d\n", k, c.requests[k])
	}

	b.WriteString("# HELP rtb_partner_timeouts_total Total partner timeouts.\n")
	b.WriteString("# TYPE rtb_partner_timeouts_total counter\n")
	for _, k := range sortedKeys(c.partnerTimeouts) {
		fmt.Fprintf(&b, "rtb_partner_timeouts_total{partner=%q} %d\n", k, c.partnerTimeouts[k])
	}

	b.WriteString("# HELP rtb_auction_duration_seconds Auction latency histogram.\n")
	b.WriteString("# TYPE rtb_auction_duration_seconds histogram\n")
	for i, bound := range histogramBoundsSec {
		fmt.Fprintf(&b, "rtb_auction_duration_seconds_bucket{le=\"%g\"} %d\n", bound, c.bucketCounts[i])
	}
	fmt.Fprintf(&b, "rtb_auction_duration_seconds_bucket{le=\"+Inf\"} %d\n", c.durationCount)
	fmt.Fprintf(&b, "rtb_auction_duration_seconds_sum %.6f\n", c.durationSumSec)
	fmt.Fprintf(&b, "rtb_auction_duration_seconds_count %d\n", c.durationCount)

	fmt.Fprintf(&b, "# TYPE rtb_events_dropped_total counter\nrtb_events_dropped_total %d\n", eventsDropped)
	fmt.Fprintf(&b, "# TYPE rtb_pending_bids_evicted_total counter\nrtb_pending_bids_evicted_total %d\n", cacheEvicted)
	fmt.Fprintf(&b, "# TYPE rtb_pending_bids_current gauge\nrtb_pending_bids_current %d\n", cacheSize)
	return b.String()
}

func sortedKeys(m map[string]int64) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
