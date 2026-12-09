package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"go-rtb-engine/internal/auction"
	"go-rtb-engine/internal/bidder"
	"go-rtb-engine/internal/campaign"
	"go-rtb-engine/internal/events"
	"go-rtb-engine/internal/metrics"
	"go-rtb-engine/internal/openrtb"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if os.Getenv("GIN_MODE") == "" {
		gin.SetMode(gin.ReleaseMode)
	}

	store := campaign.NewStore(defaultCampaigns())
	cache := campaign.NewBidCache(60*time.Second, 5*time.Second)
	collector := metrics.NewCollector()
	pub := events.NewChannelPublisher(4096, func(ev events.Event) {
		if ev.Type == "win" {
			logger.Info("win_confirmed", "bid_id", ev.BidID, "campaign_id", ev.CampaignID, "price", ev.Price)
		}
	})

	bidders := []bidder.Bidder{
		bidder.NewLocalBidder(store),
		bidder.NewPartnerBidder(bidder.PartnerConfig{
			Name:      "partner-fast",
			Seat:      "seat-fast",
			BasePrice: 2.10,
			MinDelay:  2 * time.Millisecond,
			MaxDelay:  12 * time.Millisecond,
		}),
		bidder.NewPartnerBidder(bidder.PartnerConfig{
			Name:       "partner-flaky",
			Seat:       "seat-flaky",
			BasePrice:  3.40,
			MinDelay:   8 * time.Millisecond,
			MaxDelay:   35 * time.Millisecond,
			SlowChance: 0.10,
			SlowDelay:  220 * time.Millisecond,
		}),
	}

	eng := auction.NewEngine(bidders, store, cache, pub, collector, 100*time.Millisecond, 150*time.Millisecond)
	router := newRouter(eng, cache, pub, collector)

	addr := ":8080"
	if p := os.Getenv("PORT"); p != "" {
		addr = ":" + p
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("bidder_listening", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown_signal_received")
	case err := <-errCh:
		logger.Error("server_error", "err", err)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Exact graceful drain order: stop accepting HTTP -> drain in-flight handlers -> close event channel & wait -> stop TTL reaper.
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("http_shutdown_error", "err", err)
	}
	pub.Close()
	cache.Close()
	logger.Info("shutdown_complete", "events_dropped", pub.Dropped(), "cache_evicted", cache.Evicted())
}

func newRouter(eng *auction.Engine, cache *campaign.BidCache, pub events.Publisher, col *metrics.Collector) *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())

	r.POST("/openrtb2/bid", func(c *gin.Context) {
		var req openrtb.BidRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			col.RecordRequest("invalid", 0)
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json payload"})
			return
		}
		if err := req.Validate(); err != nil {
			col.RecordRequest("invalid", 0)
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		resp, _ := eng.Run(c.Request.Context(), req)
		if resp == nil {
			c.Status(http.StatusNoContent)
			return
		}
		c.JSON(http.StatusOK, resp)
	})

	r.POST("/openrtb2/win/:bidID", func(c *gin.Context) {
		bid, ok := cache.ConfirmWin(c.Param("bidID"))
		if !ok {
			c.JSON(http.StatusNotFound, gin.H{"error": "bid not found or expired"})
			return
		}
		pub.Publish(events.Event{
			Type:       "win",
			BidID:      bid.BidID,
			CampaignID: bid.CampaignID,
			Price:      bid.Price,
			Timestamp:  time.Now().UTC(),
		})
		c.JSON(http.StatusOK, gin.H{
			"status":      "confirmed",
			"bid_id":      bid.BidID,
			"campaign_id": bid.CampaignID,
			"price":       bid.Price,
		})
	})

	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	r.GET("/metrics", func(c *gin.Context) {
		body := col.RenderPrometheus(pub.Dropped(), cache.Evicted(), cache.Len())
		c.Data(http.StatusOK, "text/plain; version=0.0.4; charset=utf-8", []byte(body))
	})

	return r
}

func defaultCampaigns() []campaign.Campaign {
	return []campaign.Campaign{
		{ID: "camp-ios-us", Name: "iOS US Gaming", TargetOS: "iOS", TargetCountry: "US", BaseCPM: 2.50, Budget: 500.0, Active: true},
		{ID: "camp-android-de", Name: "Android DE Apps", TargetOS: "Android", TargetCountry: "DE", BaseCPM: 1.90, Budget: 500.0, Active: true},
		{ID: "camp-global-fallback", Name: "Global Fallback", BaseCPM: 1.10, Budget: 1000.0, Active: true},
	}
}
