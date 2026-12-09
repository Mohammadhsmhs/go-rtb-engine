package auction

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"go-rtb-engine/internal/bidder"
	"go-rtb-engine/internal/campaign"
	"go-rtb-engine/internal/events"
	"go-rtb-engine/internal/metrics"
	"go-rtb-engine/internal/openrtb"
)

// Outcome classifies the result of an auction run.
type Outcome string

const (
	OutcomeBid     Outcome = "bid"
	OutcomeNoBid   Outcome = "nobid"
	OutcomeTimeout Outcome = "timeout"
)

type bidResult struct {
	idx  int
	cand bidder.Candidate
	ok   bool
	err  error
}

// Engine executes concurrent scatter-gather auctions across bidders.
type Engine struct {
	bidders     []bidder.Bidder
	store       *campaign.Store
	cache       *campaign.BidCache
	pub         events.Publisher
	metrics     *metrics.Collector
	defaultTMax time.Duration
	hardCapTMax time.Duration
	seq         atomic.Int64
}

// NewEngine constructs an Engine with bounded auction timeouts.
func NewEngine(
	bidders []bidder.Bidder,
	store *campaign.Store,
	cache *campaign.BidCache,
	pub events.Publisher,
	collector *metrics.Collector,
	defaultTMax, hardCapTMax time.Duration,
) *Engine {
	return &Engine{
		bidders:     bidders,
		store:       store,
		cache:       cache,
		pub:         pub,
		metrics:     collector,
		defaultTMax: defaultTMax,
		hardCapTMax: hardCapTMax,
	}
}

// Run fans out to all bidders concurrently, picks the highest valid bid, and emits an event.
func (e *Engine) Run(ctx context.Context, req openrtb.BidRequest) (*openrtb.BidResponse, Outcome) {
	start := time.Now()
	tmax := req.EffectiveTMax(e.defaultTMax, e.hardCapTMax)
	auctionCtx, cancel := context.WithTimeout(ctx, tmax)
	defer cancel()

	floor := req.Imp[0].BidFloor
	results := make(chan bidResult, len(e.bidders))
	for i, b := range e.bidders {
		go func(idx int, b bidder.Bidder) {
			cand, ok, err := b.Bid(auctionCtx, req)
			results <- bidResult{idx: idx, cand: cand, ok: ok, err: err}
		}(i, b)
	}

	responded := make([]bool, len(e.bidders))
	var candidates []bidder.Candidate
	timedOut := false

	for range len(e.bidders) {
		select {
		case res := <-results:
			responded[res.idx] = true
			if res.err != nil {
				if errors.Is(res.err, context.DeadlineExceeded) && e.metrics != nil {
					e.metrics.RecordPartnerTimeout(e.bidders[res.idx].Name())
				}
				continue
			}
			if res.ok && res.cand.Price >= floor {
				candidates = append(candidates, res.cand)
			}
		case <-auctionCtx.Done():
			timedOut = true
		}
		if timedOut {
			break
		}
	}

	if timedOut && e.metrics != nil {
		for i, ok := range responded {
			if !ok {
				e.metrics.RecordPartnerTimeout(e.bidders[i].Name())
			}
		}
	}

	slices.SortFunc(candidates, func(a, b bidder.Candidate) int {
		return cmp.Compare(b.Price, a.Price)
	})

	for _, winner := range candidates {
		if winner.IsLocal && e.store != nil && !e.store.DeductBudget(winner.CampaignID, winner.Price) {
			continue
		}

		bidID := fmt.Sprintf("bid-%d", e.seq.Add(1))
		if e.cache != nil {
			e.cache.Set(bidID, winner.CampaignID, winner.Price)
		}
		if e.pub != nil {
			e.pub.Publish(events.Event{
				Type:       string(OutcomeBid),
				RequestID:  req.ID,
				BidID:      bidID,
				Partner:    winner.Partner,
				CampaignID: winner.CampaignID,
				Price:      winner.Price,
				Timestamp:  time.Now().UTC(),
			})
		}
		if e.metrics != nil {
			e.metrics.RecordRequest(string(OutcomeBid), time.Since(start))
		}

		return &openrtb.BidResponse{
			ID:  req.ID,
			Cur: "USD",
			SeatBid: []openrtb.SeatBid{{
				Seat: winner.Seat,
				Bid: []openrtb.Bid{{
					ID:    bidID,
					ImpID: winner.ImpID,
					Price: winner.Price,
					AdID:  winner.CampaignID,
					NURL:  "/openrtb2/win/" + bidID,
				}},
			}},
		}, OutcomeBid
	}

	outcome := OutcomeNoBid
	if timedOut && len(candidates) == 0 {
		outcome = OutcomeTimeout
	}
	if e.pub != nil {
		e.pub.Publish(events.Event{
			Type:      string(outcome),
			RequestID: req.ID,
			Timestamp: time.Now().UTC(),
		})
	}
	if e.metrics != nil {
		e.metrics.RecordRequest(string(outcome), time.Since(start))
	}
	return nil, outcome
}
