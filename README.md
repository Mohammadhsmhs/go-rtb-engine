# go-rtb-engine

A low-latency OpenRTB 2.5 bidding & scatter-gather auction microservice in Go, built to practice production Go concurrency patterns cleanly and safely under `go test -race`.

## Architecture

```
POST /openrtb2/bid ──▶ Gin Router ──▶ auction.Engine (tmax <= 150ms)
                                         ├──▶ LocalBidder (campaign.Store, sync.RWMutex)
                                         ├──▶ PartnerBidder ("partner-fast")
                                         └──▶ PartnerBidder ("partner-flaky", 10% slow)
                                         │
                                         ├──▶ campaign.BidCache (60s TTL + ticker reaper)
                                         ├──▶ events.ChannelPublisher (buffered chan + select/default)
                                         └──▶ metrics.Collector (/metrics Prometheus text)
```

- `POST /openrtb2/bid`: Validates OpenRTB 2.5 `BidRequest`, runs bounded scatter-gather auction, returns `200 OK` with `BidResponse` or `204 No Content` when no bid clears `bidfloor`.
- `POST /openrtb2/win/:bidID`: Confirms a pending winning bid once before TTL expiration (`200 OK` or `404 Not Found`).
- `GET /healthz`: Health probe (`200 OK`).
- `GET /metrics`: Prometheus exposition counters and `rtb_auction_duration_seconds` latency histogram.

## The 6 Core Go Patterns Practiced

1. **Gin inside an explicit `http.Server`**: `newRouter` in [`cmd/bidder/main.go`](cmd/bidder/main.go) mounts `*gin.Engine` into `&http.Server{Handler: router}` instead of calling `router.Run()`, giving full control over `ReadHeaderTimeout` and `srv.Shutdown`.
2. **`sync.RWMutex` for read-heavy state & counters**: [`internal/campaign/store.go`](internal/campaign/store.go) (`Match` / `Snapshot` take `RLock`, `DeductBudget` takes `Lock`), [`internal/campaign/bid_cache.go`](internal/campaign/bid_cache.go), and [`internal/metrics/metrics.go`](internal/metrics/metrics.go).
3. **Buffered channel with `select`/`default` backpressure**: [`internal/events/publisher.go`](internal/events/publisher.go) (`ChannelPublisher.Publish`) enqueues events without blocking the auction hot path, dropping and counting overflow via `atomic.Int64`.
4. **Exact graceful shutdown order**: [`cmd/bidder/main.go`](cmd/bidder/main.go) uses `signal.NotifyContext` → `srv.Shutdown(shutdownCtx)` (drains in-flight HTTP handlers) → `pub.Close()` (`close(ch)` → `wg.Wait()`) → `cache.Close()`.
5. **TTL cleanup with `time.Ticker`**: [`internal/campaign/bid_cache.go`](internal/campaign/bid_cache.go) runs a background `reapLoop` goroutine (`time.NewTicker`) that evicts expired pending bids and exits cleanly via `done` channel + `sync.WaitGroup`.
6. **Zero data races under `-race`**: Verified with `go test -race -cover ./...` across concurrent budget deductions, TTL cache evictions, event backpressure, scatter-gather timeouts, and Gin HTTP handlers.

## Running Locally

```bash
# Run unit & race tests
go vet ./...
go test -race -cover ./...

# Start the bidder server (:8080)
go run ./cmd/bidder

# Send a sample OpenRTB 2.5 bid request
curl -i -X POST http://localhost:8080/openrtb2/bid \
  -H 'Content-Type: application/json' \
  -d '{"id":"req-1","imp":[{"id":"imp-1","bidfloor":1.0}],"device":{"os":"iOS","geo":{"country":"US"}},"tmax":120}'

# Run the built-in load generator against a running bidder
go run ./cmd/loadgen -workers 32 -duration 10s
```

### Docker

```bash
docker compose up --build
```

## Measured Results (Apple M4 Pro, `go1.27.5 darwin/arm64`)

Parallel engine benchmark (`go test -bench=BenchmarkEngineRun -benchmem ./internal/auction`):

- `1,125 ns/op` | `1,962 B/op` | `21 allocs/op` (in-process local + fast partner scatter-gather)

## What Worked in v1 & What I'd Change at Scale

- **Budget pacing & campaign state**: Single-node `sync.RWMutex` in [`internal/campaign/store.go`](internal/campaign/store.go) keeps v1 simple and race-free. Across multiple Kubernetes pods, I'd move shared pacing to Redis/ElastiCache (local micro-budget leases synced periodically) and load campaign configs from a shared store.
- **Event pipeline**: `ChannelPublisher` decouples auction latency from event logging and drops gracefully under backpressure. In production, I'd swap the `events.Publisher` implementation for a batched async Kafka producer.
- **Pending bid TTL cache**: In-memory `BidCache` works for single-instance win notices; multi-instance deployments need Redis (with native key TTL) so any pod can serve `POST /openrtb2/win/:bidID` regardless of which pod won the bid.
- **Serialization & GC**: Uses standard `encoding/json` via Gin binding; under higher RPS, profiling with `pprof` would guide introducing `sync.Pool` for request structs or code-generated JSON if allocations affect p99.
