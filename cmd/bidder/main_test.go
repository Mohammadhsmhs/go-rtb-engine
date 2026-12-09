package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"go-rtb-engine/internal/auction"
	"go-rtb-engine/internal/bidder"
	"go-rtb-engine/internal/campaign"
	"go-rtb-engine/internal/events"
	"go-rtb-engine/internal/metrics"
	"go-rtb-engine/internal/openrtb"
)

func setupTestRouter(t *testing.T) (*gin.Engine, func()) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	store := campaign.NewStore([]campaign.Campaign{{
		ID:            "camp-ios-us",
		Name:          "iOS US",
		TargetOS:      "iOS",
		TargetCountry: "US",
		BaseCPM:       2.50,
		Budget:        100.0,
		Active:        true,
	}})
	cache := campaign.NewBidCache(time.Second, 200*time.Millisecond)
	pub := events.NewChannelPublisher(32, nil)
	col := metrics.NewCollector()
	eng := auction.NewEngine([]bidder.Bidder{bidder.NewLocalBidder(store)}, store, cache, pub, col, 100*time.Millisecond, 150*time.Millisecond)

	cleanup := func() {
		pub.Close()
		cache.Close()
	}
	return newRouter(eng, cache, pub, col), cleanup
}

func TestHTTPEndpoints(t *testing.T) {
	router, cleanup := setupTestRouter(t)
	defer cleanup()

	// 1. Valid bid -> 200 OK + Win notice -> 200 OK -> duplicate 404.
	bidBody := `{"id":"req-1","imp":[{"id":"imp-1","bidfloor":1.0}],"device":{"os":"iOS","geo":{"country":"US"}},"tmax":100}`
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/openrtb2/bid", bytes.NewBufferString(bidBody))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /openrtb2/bid status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	var resp openrtb.BidResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	winURL := resp.SeatBid[0].Bid[0].NURL

	wWin := httptest.NewRecorder()
	router.ServeHTTP(wWin, httptest.NewRequest(http.MethodPost, winURL, nil))
	if wWin.Code != http.StatusOK {
		t.Fatalf("POST %s status = %d, want 200", winURL, wWin.Code)
	}

	wDup := httptest.NewRecorder()
	router.ServeHTTP(wDup, httptest.NewRequest(http.MethodPost, winURL, nil))
	if wDup.Code != http.StatusNotFound {
		t.Fatalf("duplicate win status = %d, want 404", wDup.Code)
	}

	// 2. Floor too high -> 204 No Content.
	noBidBody := `{"id":"req-2","imp":[{"id":"imp-1","bidfloor":99.0}],"device":{"os":"iOS","geo":{"country":"US"}}}`
	wNoBid := httptest.NewRecorder()
	reqNoBid := httptest.NewRequest(http.MethodPost, "/openrtb2/bid", bytes.NewBufferString(noBidBody))
	reqNoBid.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(wNoBid, reqNoBid)
	if wNoBid.Code != http.StatusNoContent {
		t.Fatalf("no-bid status = %d, want 204", wNoBid.Code)
	}

	// 3. Invalid request -> 400 Bad Request.
	wBad := httptest.NewRecorder()
	reqBad := httptest.NewRequest(http.MethodPost, "/openrtb2/bid", bytes.NewBufferString(`{"id":""}`))
	reqBad.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(wBad, reqBad)
	if wBad.Code != http.StatusBadRequest {
		t.Fatalf("invalid status = %d, want 400", wBad.Code)
	}

	// 4. Healthz and metrics.
	wHealth := httptest.NewRecorder()
	router.ServeHTTP(wHealth, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if wHealth.Code != http.StatusOK {
		t.Fatalf("/healthz status = %d, want 200", wHealth.Code)
	}

	wMetrics := httptest.NewRecorder()
	router.ServeHTTP(wMetrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if wMetrics.Code != http.StatusOK || !strings.Contains(wMetrics.Body.String(), "rtb_requests_total") {
		t.Fatalf("/metrics unexpected response: status=%d body=%s", wMetrics.Code, wMetrics.Body.String())
	}
}
