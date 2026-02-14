package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sync/atomic"
	"time"

	"redis-cold-storage-demo/backend/internal/config"
	"redis-cold-storage-demo/backend/internal/delta"
	"redis-cold-storage-demo/backend/internal/store"
)

type workerMetrics struct {
	flushRuns          atomic.Int64
	flushErrors        atomic.Int64
	usersFlushed       atomic.Int64
	totalFlushDuration atomic.Int64
	lastFlushUnixMs    atomic.Int64
}

type workerMetricsResponse struct {
	FlushRuns          int64 `json:"flushRuns"`
	FlushErrors        int64 `json:"flushErrors"`
	UsersFlushed       int64 `json:"usersFlushed"`
	AvgFlushDurationMs int64 `json:"avgFlushDurationMs"`
	LastFlushUnixMs    int64 `json:"lastFlushUnixMs"`
}

func main() {
	ctx := context.Background()
	cfg := config.WorkerFromEnv()

	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("init store: %v", err)
	}
	defer st.Close()

	deltaRepo := delta.New(cfg.RedisAddr)
	defer deltaRepo.Close() //nolint:errcheck

	if err := deltaRepo.Ping(ctx); err != nil {
		log.Fatalf("ping redis: %v", err)
	}

	log.Printf("worker started: interval=%s batch_size=%d", cfg.FlushInterval, cfg.BatchSize)
	metrics := &workerMetrics{}
	go serveMetrics(cfg.MetricsAddr, metrics)

	ticker := time.NewTicker(cfg.FlushInterval)
	defer ticker.Stop()

	for {
		if err := flushOnce(ctx, st, deltaRepo, cfg.BatchSize, metrics); err != nil {
			log.Printf("flush error: %v", err)
		}
		<-ticker.C
	}
}

func flushOnce(ctx context.Context, st *store.Store, deltaRepo *delta.Repo, batchSize int, metrics *workerMetrics) error {
	start := time.Now()
	metrics.flushRuns.Add(1)

	userIDs, err := deltaRepo.TakeDirtyUsers(ctx, int64(batchSize))
	if err != nil {
		metrics.flushErrors.Add(1)
		return err
	}
	if len(userIDs) == 0 {
		metrics.totalFlushDuration.Add(time.Since(start).Milliseconds())
		metrics.lastFlushUnixMs.Store(time.Now().UnixMilli())
		return nil
	}

	deltas, err := deltaRepo.GetDeltas(ctx, userIDs)
	if err != nil {
		metrics.flushErrors.Add(1)
		return err
	}
	if len(deltas) == 0 {
		metrics.totalFlushDuration.Add(time.Since(start).Milliseconds())
		metrics.lastFlushUnixMs.Store(time.Now().UnixMilli())
		return nil
	}

	rows := make([]store.DeltaRow, 0, len(deltas))
	for _, d := range deltas {
		rows = append(rows, store.DeltaRow{
			UserID:      d.UserID,
			GoldDelta:   d.Gold,
			ClicksDelta: d.Clicks,
		})
	}

	if err := st.ApplyDeltas(ctx, rows); err != nil {
		metrics.flushErrors.Add(1)
		return err
	}

	if err := deltaRepo.AckApplied(ctx, deltas); err != nil {
		metrics.flushErrors.Add(1)
		return err
	}

	metrics.usersFlushed.Add(int64(len(rows)))
	metrics.totalFlushDuration.Add(time.Since(start).Milliseconds())
	metrics.lastFlushUnixMs.Store(time.Now().UnixMilli())

	log.Printf("flushed %d users", len(rows))
	return nil
}

func serveMetrics(addr string, metrics *workerMetrics) {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok")) //nolint:errcheck
	})
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, _ *http.Request) {
		flushRuns := metrics.flushRuns.Load()
		avgDuration := int64(0)
		if flushRuns > 0 {
			avgDuration = metrics.totalFlushDuration.Load() / flushRuns
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(workerMetricsResponse{
			FlushRuns:          flushRuns,
			FlushErrors:        metrics.flushErrors.Load(),
			UsersFlushed:       metrics.usersFlushed.Load(),
			AvgFlushDurationMs: avgDuration,
			LastFlushUnixMs:    metrics.lastFlushUnixMs.Load(),
		})
	})

	log.Printf("worker metrics listening on %s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Printf("worker metrics server error: %v", err)
	}
}
