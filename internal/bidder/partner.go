package bidder

import (
	"context"
	"math/rand/v2"
	"time"

	"go-rtb-engine/internal/openrtb"
)

// PartnerConfig configures a simulated external DSP partner.
type PartnerConfig struct {
	Name       string
	Seat       string
	BasePrice  float64
	MinDelay   time.Duration
	MaxDelay   time.Duration
	SlowChance float64
	SlowDelay  time.Duration
}

// PartnerBidder simulates an external OpenRTB partner with configurable latency jitter.
type PartnerBidder struct {
	cfg PartnerConfig
}

// NewPartnerBidder creates a simulated external DSP bidder.
func NewPartnerBidder(cfg PartnerConfig) *PartnerBidder {
	return &PartnerBidder{cfg: cfg}
}

func (p *PartnerBidder) Name() string {
	return p.cfg.Name
}

// Bid simulates network latency and respects context cancellation without leaking timers.
func (p *PartnerBidder) Bid(ctx context.Context, req openrtb.BidRequest) (Candidate, bool, error) {
	if len(req.Imp) == 0 {
		return Candidate{}, false, nil
	}

	delay := p.sampleDelay()
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()

		select {
		case <-ctx.Done():
			return Candidate{}, false, ctx.Err()
		case <-timer.C:
		}
	} else if err := ctx.Err(); err != nil {
		return Candidate{}, false, err
	}

	imp := req.Imp[0]
	if p.cfg.BasePrice < imp.BidFloor {
		return Candidate{}, false, nil
	}
	return Candidate{
		Partner:    p.cfg.Name,
		Seat:       p.cfg.Seat,
		CampaignID: p.cfg.Name + "-creative",
		ImpID:      imp.ID,
		Price:      p.cfg.BasePrice,
		IsLocal:    false,
	}, true, nil
}

func (p *PartnerBidder) sampleDelay() time.Duration {
	if p.cfg.SlowChance > 0 && rand.Float64() < p.cfg.SlowChance {
		return p.cfg.SlowDelay
	}
	if p.cfg.MaxDelay <= p.cfg.MinDelay {
		return p.cfg.MinDelay
	}
	span := p.cfg.MaxDelay - p.cfg.MinDelay
	return p.cfg.MinDelay + time.Duration(rand.Int64N(int64(span)))
}
