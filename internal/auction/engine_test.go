package auction

import (
	"context"
	"sync"
	"testing"
	"time"

	"go-rtb-engine/internal/bidder"
	"go-rtb-engine/internal/campaign"
	"go-rtb-engine/internal/events"
	"go-rtb-engine/internal/metrics"
	"go-rtb-engine/internal/openrtb"
)

func testRequest(floor float64, tmaxMs int) openrtb.BidRequest {
	return openrtb.BidRequest{
		ID:     "req-1",
		Imp:    []openrtb.Imp{{ID: "imp-1", BidFloor: floor}},
		Device: &openrtb.Device{OS: "iOS", Geo: &openrtb.Geo{Country: "US"}},
		TMax:   tmaxMs,
	}
}

func TestEngineRun(t *testing.T) {
	tests := []struct {
		name        string
		floor       float64
		tmaxMs      int
		bidders     func(*campaign.Store) []bidder.Bidder
		budget      float64
		wantOutcome Outcome
		wantSeat    string
	}{
		{
			name:   "highest partner wins over local",
			floor:  1.0,
			tmaxMs: 100,
			budget: 10.0,
			bidders: func(s *campaign.Store) []bidder.Bidder {
				return []bidder.Bidder{
					bidder.NewLocalBidder(s),
					bidder.NewPartnerBidder(bidder.PartnerConfig{Name: "dsp-a", Seat: "seat-a", BasePrice: 3.50}),
				}
			},
			wantOutcome: OutcomeBid,
			wantSeat:    "seat-a",
		},
		{
			name:   "slow partner times out while fast bidder wins",
			floor:  1.0,
			tmaxMs: 30,
			budget: 10.0,
			bidders: func(s *campaign.Store) []bidder.Bidder {
				return []bidder.Bidder{
					bidder.NewLocalBidder(s),
					bidder.NewPartnerBidder(bidder.PartnerConfig{
						Name:      "dsp-slow",
						Seat:      "seat-slow",
						BasePrice: 9.99,
						MinDelay:  120 * time.Millisecond,
						MaxDelay:  120 * time.Millisecond,
					}),
				}
			},
			wantOutcome: OutcomeBid,
			wantSeat:    "internal",
		},
		{
			name:   "all bids below floor return nobid",
			floor:  5.0,
			tmaxMs: 50,
			budget: 10.0,
			bidders: func(s *campaign.Store) []bidder.Bidder {
				return []bidder.Bidder{
					bidder.NewLocalBidder(s),
					bidder.NewPartnerBidder(bidder.PartnerConfig{Name: "dsp-low", Seat: "seat-low", BasePrice: 2.0}),
				}
			},
			wantOutcome: OutcomeNoBid,
		},
		{
			name:   "all partners timeout returns timeout outcome",
			floor:  1.0,
			tmaxMs: 20,
			budget: 0,
			bidders: func(_ *campaign.Store) []bidder.Bidder {
				return []bidder.Bidder{
					bidder.NewPartnerBidder(bidder.PartnerConfig{
						Name:      "dsp-slow",
						Seat:      "seat-slow",
						BasePrice: 4.0,
						MinDelay:  80 * time.Millisecond,
						MaxDelay:  80 * time.Millisecond,
					}),
				}
			},
			wantOutcome: OutcomeTimeout,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := campaign.NewStore([]campaign.Campaign{{
				ID:            "camp-1",
				Name:          "iOS US",
				TargetOS:      "iOS",
				TargetCountry: "US",
				BaseCPM:       2.0,
				Budget:        tc.budget,
				Active:        true,
			}})
			cache := campaign.NewBidCache(time.Second, 200*time.Millisecond)
			defer cache.Close()
			pub := events.NewChannelPublisher(16, nil)
			defer pub.Close()
			col := metrics.NewCollector()

			eng := NewEngine(tc.bidders(store), store, cache, pub, col, 100*time.Millisecond, 150*time.Millisecond)
			resp, outcome := eng.Run(context.Background(), testRequest(tc.floor, tc.tmaxMs))
			if outcome != tc.wantOutcome {
				t.Fatalf("outcome = %s, want %s", outcome, tc.wantOutcome)
			}
			if tc.wantOutcome == OutcomeBid {
				if resp == nil || len(resp.SeatBid) != 1 || resp.SeatBid[0].Seat != tc.wantSeat {
					t.Fatalf("unexpected bid response: %+v", resp)
				}
			} else if resp != nil {
				t.Fatalf("expected nil response on %s, got %+v", outcome, resp)
			}
		})
	}
}

func TestEngineConcurrentRaceAndBudget(t *testing.T) {
	store := campaign.NewStore([]campaign.Campaign{{
		ID:            "camp-1",
		TargetOS:      "iOS",
		TargetCountry: "US",
		BaseCPM:       1.85,
		Budget:        0.02, // 10 impressions at 2.00 CPM ($0.002/imp)
		Active:        true,
	}})
	cache := campaign.NewBidCache(time.Second, 200*time.Millisecond)
	defer cache.Close()
	pub := events.NewChannelPublisher(64, nil)
	defer pub.Close()
	col := metrics.NewCollector()

	eng := NewEngine([]bidder.Bidder{bidder.NewLocalBidder(store)}, store, cache, pub, col, 100*time.Millisecond, 150*time.Millisecond)

	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			eng.Run(context.Background(), testRequest(1.0, 50))
		}()
	}
	wg.Wait()

	snap := store.Snapshot()
	if snap[0].Impressions != 10 || snap[0].Spent > snap[0].Budget+1e-9 {
		t.Fatalf("concurrent auction violated budget: %+v", snap[0])
	}
}

func BenchmarkEngineRun(b *testing.B) {
	store := campaign.NewStore([]campaign.Campaign{{
		ID:            "camp-bench",
		TargetOS:      "iOS",
		TargetCountry: "US",
		BaseCPM:       2.5,
		Budget:        1_000_000,
		Active:        true,
	}})
	cache := campaign.NewBidCache(time.Minute, time.Minute)
	defer cache.Close()
	pub := events.NewChannelPublisher(4096, nil)
	defer pub.Close()
	col := metrics.NewCollector()

	eng := NewEngine([]bidder.Bidder{
		bidder.NewLocalBidder(store),
		bidder.NewPartnerBidder(bidder.PartnerConfig{Name: "fast-dsp", Seat: "seat-1", BasePrice: 3.1}),
	}, store, cache, pub, col, 100*time.Millisecond, 150*time.Millisecond)

	req := testRequest(1.0, 100)
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			eng.Run(context.Background(), req)
		}
	})
}
