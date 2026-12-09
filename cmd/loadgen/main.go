package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	url := flag.String("url", "http://localhost:8080/openrtb2/bid", "bidder endpoint URL")
	workers := flag.Int("workers", 32, "concurrent worker goroutines")
	duration := flag.Duration("duration", 10*time.Second, "load test duration")
	flag.Parse()

	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        *workers * 2,
			MaxIdleConnsPerHost: *workers * 2,
			IdleConnTimeout:     30 * time.Second,
		},
	}

	payload := []byte(`{"id":"load-1","imp":[{"id":"imp-1","bidfloor":1.0}],"device":{"os":"iOS","geo":{"country":"US"}},"tmax":120}`)
	deadline := time.Now().Add(*duration)

	var ok200, ok204, errs atomic.Int64
	var mu sync.Mutex
	latencies := make([]time.Duration, 0, 10000)

	var wg sync.WaitGroup
	start := time.Now()
	for range *workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			local := make([]time.Duration, 0, 1024)
			for time.Now().Before(deadline) {
				reqStart := time.Now()
				resp, err := client.Post(*url, "application/json", bytes.NewReader(payload))
				elapsed := time.Since(reqStart)
				if err != nil {
					errs.Add(1)
					continue
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()

				switch resp.StatusCode {
				case http.StatusOK:
					ok200.Add(1)
				case http.StatusNoContent:
					ok204.Add(1)
				default:
					errs.Add(1)
				}
				local = append(local, elapsed)
			}
			mu.Lock()
			latencies = append(latencies, local...)
			mu.Unlock()
		}()
	}
	wg.Wait()
	totalElapsed := time.Since(start)

	total := ok200.Load() + ok204.Load() + errs.Load()
	rps := float64(total) / totalElapsed.Seconds()
	slices.Sort(latencies)

	fmt.Printf("Duration: %s | Workers: %d | Total: %d | RPS: %.1f\n", totalElapsed.Round(time.Millisecond), *workers, total, rps)
	fmt.Printf("200 OK: %d | 204 No Content: %d | Errors: %d\n", ok200.Load(), ok204.Load(), errs.Load())
	if len(latencies) > 0 {
		fmt.Printf("Latency p50: %s | p95: %s | p99: %s\n",
			percentile(latencies, 0.50),
			percentile(latencies, 0.95),
			percentile(latencies, 0.99),
		)
	}
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	idx := int(float64(len(sorted)-1) * p)
	return sorted[idx].Round(time.Microsecond)
}
