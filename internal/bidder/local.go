package bidder

import (
	"context"
	"strings"

	"go-rtb-engine/internal/campaign"
	"go-rtb-engine/internal/openrtb"
)

// LocalBidder evaluates internal campaigns stored in campaign.Store.
type LocalBidder struct {
	name  string
	store *campaign.Store
}

// NewLocalBidder constructs an internal campaign bidder.
func NewLocalBidder(store *campaign.Store) *LocalBidder {
	return &LocalBidder{
		name:  "local",
		store: store,
	}
}

func (b *LocalBidder) Name() string {
	return b.name
}

// Bid finds the highest-scoring eligible campaign that clears the impression floor.
func (b *LocalBidder) Bid(ctx context.Context, req openrtb.BidRequest) (Candidate, bool, error) {
	if err := ctx.Err(); err != nil {
		return Candidate{}, false, err
	}
	if len(req.Imp) == 0 || req.Device == nil {
		return Candidate{}, false, nil
	}

	imp := req.Imp[0]
	matches := b.store.Match(req.Device.OS, req.Country(), imp.BidFloor)
	if len(matches) == 0 {
		return Candidate{}, false, nil
	}

	var best Candidate
	var hasBest bool
	for _, c := range matches {
		score := c.BaseCPM
		if c.TargetOS != "" && strings.EqualFold(c.TargetOS, req.Device.OS) &&
			c.TargetCountry != "" && strings.EqualFold(c.TargetCountry, req.Country()) {
			score += 0.15
		}
		if score < imp.BidFloor {
			continue
		}
		if !hasBest || score > best.Price {
			best = Candidate{
				Partner:    b.name,
				Seat:       "internal",
				CampaignID: c.ID,
				ImpID:      imp.ID,
				Price:      score,
				IsLocal:    true,
			}
			hasBest = true
		}
	}
	return best, hasBest, nil
}
