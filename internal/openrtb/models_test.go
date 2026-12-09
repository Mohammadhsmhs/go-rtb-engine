package openrtb

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestBidRequestJSONRoundTrip(t *testing.T) {
	raw := `{
		"id": "req-123",
		"imp": [{"id": "imp-1", "bidfloor": 1.25, "bidfloorcur": "USD"}],
		"device": {"os": "iOS", "geo": {"country": "US"}},
		"tmax": 120
	}`

	var req BidRequest
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatalf("unmarshal request: %v", err)
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}
	if got := req.Country(); got != "US" {
		t.Fatalf("Country() = %q, want US", got)
	}

	resp := BidResponse{
		ID: req.ID,
		SeatBid: []SeatBid{{
			Seat: "local",
			Bid: []Bid{{
				ID:    "bid-1",
				ImpID: "imp-1",
				Price: 2.50,
				AdID:  "camp-1",
				NURL:  "/openrtb2/win/bid-1",
			}},
		}},
		Cur: "USD",
	}
	encoded, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}

	var decoded BidResponse
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if decoded.ID != resp.ID || len(decoded.SeatBid) != 1 || decoded.SeatBid[0].Bid[0].Price != 2.50 {
		t.Fatalf("unexpected round-trip response: %+v", decoded)
	}
}

func TestBidRequestValidate(t *testing.T) {
	tests := []struct {
		name    string
		req     BidRequest
		wantErr error
	}{
		{
			name: "valid request with zero floor",
			req: BidRequest{
				ID:     "req-1",
				Imp:    []Imp{{ID: "imp-1", BidFloor: 0}},
				Device: &Device{OS: "Android"},
			},
			wantErr: nil,
		},
		{
			name: "missing request id",
			req: BidRequest{
				Imp:    []Imp{{ID: "imp-1"}},
				Device: &Device{OS: "iOS"},
			},
			wantErr: ErrMissingRequestID,
		},
		{
			name: "empty imp slice",
			req: BidRequest{
				ID:     "req-1",
				Device: &Device{OS: "iOS"},
			},
			wantErr: ErrNoImpressions,
		},
		{
			name: "missing imp id",
			req: BidRequest{
				ID:     "req-1",
				Imp:    []Imp{{BidFloor: 1.0}},
				Device: &Device{OS: "iOS"},
			},
			wantErr: ErrMissingImpID,
		},
		{
			name: "negative bidfloor",
			req: BidRequest{
				ID:     "req-1",
				Imp:    []Imp{{ID: "imp-1", BidFloor: -0.01}},
				Device: &Device{OS: "iOS"},
			},
			wantErr: ErrNegativeBidFloor,
		},
		{
			name: "nil device",
			req: BidRequest{
				ID:  "req-1",
				Imp: []Imp{{ID: "imp-1", BidFloor: 0.5}},
			},
			wantErr: ErrMissingDevice,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.req.Validate()
			if tc.wantErr == nil && err != nil {
				t.Fatalf("Validate() unexpected error: %v", err)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("Validate() error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestEffectiveTMax(t *testing.T) {
	const (
		def = 100 * time.Millisecond
		cap = 150 * time.Millisecond
	)

	tests := []struct {
		name string
		tmax int
		want time.Duration
	}{
		{name: "zero defaults", tmax: 0, want: def},
		{name: "negative defaults", tmax: -10, want: def},
		{name: "within cap", tmax: 80, want: 80 * time.Millisecond},
		{name: "exact cap", tmax: 150, want: 150 * time.Millisecond},
		{name: "above cap clamped", tmax: 500, want: cap},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := BidRequest{TMax: tc.tmax}
			if got := req.EffectiveTMax(def, cap); got != tc.want {
				t.Fatalf("EffectiveTMax() = %v, want %v", got, tc.want)
			}
		})
	}
}
