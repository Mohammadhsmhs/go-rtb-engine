package openrtb

import (
	"errors"
	"fmt"
	"time"
)

var (
	ErrMissingRequestID = errors.New("openrtb: missing request id")
	ErrNoImpressions    = errors.New("openrtb: at least one impression is required")
	ErrMissingImpID     = errors.New("openrtb: missing impression id")
	ErrNegativeBidFloor = errors.New("openrtb: bidfloor cannot be negative")
	ErrMissingDevice    = errors.New("openrtb: device is required")
)

// BidRequest models a minimal OpenRTB 2.5 bid request.
type BidRequest struct {
	ID     string  `json:"id"`
	Imp    []Imp   `json:"imp"`
	Device *Device `json:"device"`
	TMax   int     `json:"tmax,omitempty"`
}

// Imp describes an ad impression slot being auctioned.
type Imp struct {
	ID          string  `json:"id"`
	BidFloor    float64 `json:"bidfloor,omitempty"`
	BidFloorCur string  `json:"bidfloorcur,omitempty"`
}

// Device describes the user device receiving the ad.
type Device struct {
	OS  string `json:"os,omitempty"`
	Geo *Geo   `json:"geo,omitempty"`
}

// Geo describes the approximate location of the device.
type Geo struct {
	Country string `json:"country,omitempty"`
}

// BidResponse models an OpenRTB 2.5 bid response.
type BidResponse struct {
	ID      string    `json:"id"`
	SeatBid []SeatBid `json:"seatbid,omitempty"`
	Cur     string    `json:"cur,omitempty"`
}

// SeatBid groups bids submitted on behalf of a single buyer seat.
type SeatBid struct {
	Bid  []Bid  `json:"bid"`
	Seat string `json:"seat,omitempty"`
}

// Bid represents a single winning or candidate ad bid.
type Bid struct {
	ID    string  `json:"id"`
	ImpID string  `json:"impid"`
	Price float64 `json:"price"`
	AdID  string  `json:"adid,omitempty"`
	NURL  string  `json:"nurl,omitempty"`
}

// Validate checks required OpenRTB 2.5 fields before running an auction.
func (r BidRequest) Validate() error {
	if r.ID == "" {
		return ErrMissingRequestID
	}
	if len(r.Imp) == 0 {
		return ErrNoImpressions
	}
	for i, imp := range r.Imp {
		if imp.ID == "" {
			return fmt.Errorf("%w at index %d", ErrMissingImpID, i)
		}
		if imp.BidFloor < 0 {
			return fmt.Errorf("%w for imp %q", ErrNegativeBidFloor, imp.ID)
		}
	}
	if r.Device == nil {
		return ErrMissingDevice
	}
	return nil
}

// Country returns the ISO country code from device geo or an empty string.
func (r BidRequest) Country() string {
	if r.Device == nil || r.Device.Geo == nil {
		return ""
	}
	return r.Device.Geo.Country
}

// EffectiveTMax computes the bounded auction timeout from TMax (in ms).
func (r BidRequest) EffectiveTMax(defaultMax, hardCap time.Duration) time.Duration {
	if r.TMax <= 0 {
		return min(defaultMax, hardCap)
	}
	d := time.Duration(r.TMax) * time.Millisecond
	return min(d, hardCap)
}
