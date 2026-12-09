package campaign

import (
	"strings"
	"sync"
)

// Campaign defines targeting, pricing, and budget pacing state.
type Campaign struct {
	ID            string
	Name          string
	TargetOS      string
	TargetCountry string
	BaseCPM       float64
	Budget        float64
	Spent         float64
	Impressions   int64
	Active        bool
}

// Store provides concurrency-safe campaign lookups and atomic budget deductions.
type Store struct {
	mu        sync.RWMutex
	campaigns map[string]*Campaign
	order     []string
}

// NewStore initializes a thread-safe campaign store from initial campaigns.
func NewStore(initial []Campaign) *Store {
	s := &Store{
		campaigns: make(map[string]*Campaign, len(initial)),
		order:     make([]string, 0, len(initial)),
	}
	for _, c := range initial {
		copyCamp := c
		if _, exists := s.campaigns[c.ID]; !exists {
			s.order = append(s.order, c.ID)
		}
		s.campaigns[c.ID] = &copyCamp
	}
	return s
}

// Match returns copies of active campaigns matching OS, country, floor, and remaining budget.
func (s *Store) Match(osName, country string, bidFloor float64) []Campaign {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var matched []Campaign
	for _, id := range s.order {
		c := s.campaigns[id]
		if !c.Active || c.BaseCPM < bidFloor {
			continue
		}
		if c.Spent+(c.BaseCPM/1000.0) > c.Budget+1e-9 {
			continue
		}
		if c.TargetOS != "" && !strings.EqualFold(c.TargetOS, osName) {
			continue
		}
		if c.TargetCountry != "" && !strings.EqualFold(c.TargetCountry, country) {
			continue
		}
		matched = append(matched, *c)
	}
	return matched
}

// DeductBudget atomically charges a single impression (cpmPrice / 1000) if budget allows.
func (s *Store) DeductBudget(campaignID string, cpmPrice float64) bool {
	if cpmPrice < 0 {
		return false
	}
	cost := cpmPrice / 1000.0

	s.mu.Lock()
	defer s.mu.Unlock()

	c, ok := s.campaigns[campaignID]
	if !ok || !c.Active || c.Spent+cost > c.Budget+1e-9 {
		return false
	}
	c.Spent += cost
	c.Impressions++
	return true
}

// Snapshot returns a copy of all campaigns for safe inspection.
func (s *Store) Snapshot() []Campaign {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]Campaign, 0, len(s.order))
	for _, id := range s.order {
		out = append(out, *s.campaigns[id])
	}
	return out
}
