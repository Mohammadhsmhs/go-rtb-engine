package campaign

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStoreMatchAndConcurrentDeduct(t *testing.T) {
	// Budget 0.05 allows exactly 25 impressions at 2.00 CPM ($0.002/imp).
	store := NewStore([]Campaign{
		{
			ID:            "camp-ios-us",
			Name:          "US iOS",
			TargetOS:      "iOS",
			TargetCountry: "US",
			BaseCPM:       2.0,
			Budget:        0.05,
			Active:        true,
		},
		{
			ID:            "camp-inactive",
			Name:          "Paused",
			TargetOS:      "iOS",
			TargetCountry: "US",
			BaseCPM:       5.0,
			Budget:        10.0,
			Active:        false,
		},
	})

	matched := store.Match("ios", "us", 1.5)
	if len(matched) != 1 || matched[0].ID != "camp-ios-us" {
		t.Fatalf("unexpected match result: %+v", matched)
	}
	if len(store.Match("Android", "US", 1.0)) != 0 {
		t.Fatal("expected zero matches for Android")
	}
	if len(store.Match("iOS", "US", 3.0)) != 0 {
		t.Fatal("expected zero matches above BaseCPM floor")
	}

	const workers = 64
	var wg sync.WaitGroup
	var wins atomic.Int64
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if store.DeductBudget("camp-ios-us", 2.0) {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := wins.Load(); got != 25 {
		t.Fatalf("expected exactly 25 budget deductions, got %d", got)
	}
	snap := store.Snapshot()
	if snap[0].Impressions != 25 || snap[0].Spent > snap[0].Budget+1e-9 {
		t.Fatalf("budget invariant violated: %+v", snap[0])
	}
}

func TestBidCacheConfirmAndTTLEviction(t *testing.T) {
	cache := NewBidCache(35*time.Millisecond, 10*time.Millisecond)
	defer cache.Close()

	cache.Set("bid-1", "camp-1", 2.50)
	if cache.Len() != 1 {
		t.Fatalf("Len() = %d, want 1", cache.Len())
	}

	// First confirmation succeeds; duplicate confirmation fails.
	bid, ok := cache.ConfirmWin("bid-1")
	if !ok || bid.CampaignID != "camp-1" {
		t.Fatalf("expected win confirmation, got (%+v, %v)", bid, ok)
	}
	if _, dup := cache.ConfirmWin("bid-1"); dup {
		t.Fatal("expected duplicate win confirmation to fail")
	}

	// Unconfirmed bid expires and is evicted by background reaper.
	cache.Set("bid-2", "camp-1", 3.00)
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if cache.Len() == 0 && cache.Evicted() >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if cache.Len() != 0 || cache.Evicted() < 1 {
		t.Fatalf("expected reaper to evict expired bid: len=%d evicted=%d", cache.Len(), cache.Evicted())
	}
	if _, ok := cache.ConfirmWin("bid-2"); ok {
		t.Fatal("expected expired bid not to confirm")
	}
}
