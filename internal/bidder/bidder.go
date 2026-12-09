package bidder

import (
	"context"

	"go-rtb-engine/internal/openrtb"
)

// Candidate represents a single bidder's offer for an impression.
type Candidate struct {
	Partner    string
	Seat       string
	CampaignID string
	ImpID      string
	Price      float64
	IsLocal    bool
}

// Bidder evaluates an OpenRTB request and optionally returns a bid candidate.
type Bidder interface {
	Name() string
	Bid(ctx context.Context, req openrtb.BidRequest) (Candidate, bool, error)
}
