package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"redis-cold-storage-demo/backend/internal/config"
	"redis-cold-storage-demo/backend/internal/delta"
	"redis-cold-storage-demo/backend/internal/store"
)

type server struct {
	store *store.Store
	delta *delta.Repo
	m     apiMetrics
}

type batchEventsRequest struct {
	UserID string `json:"userId"`
	Clicks int64  `json:"clicks"`
}

type stateResponse struct {
	UserID          string    `json:"userId"`
	CommittedGold   int64     `json:"committedGold"`
	CommittedClicks int64     `json:"committedClicks"`
	PendingGold     int64     `json:"pendingGold"`
	PendingClicks   int64     `json:"pendingClicks"`
	TotalGold       int64     `json:"totalGold"`
	TotalClicks     int64     `json:"totalClicks"`
	Level           int       `json:"level"`
	FarmPlots       int       `json:"farmPlots"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

type apiMetrics struct {
	batchesReceived   atomic.Int64
	batchClicksTotal  atomic.Int64
	batchErrors       atomic.Int64
	stateReads        atomic.Int64
	lastBatchUnixMs   atomic.Int64
	lastStateReadUnix atomic.Int64
}

type apiMetricsResponse struct {
	BatchesReceived int64 `json:"batchesReceived"`
	BatchClicks     int64 `json:"batchClicks"`
	BatchErrors     int64 `json:"batchErrors"`
	StateReads      int64 `json:"stateReads"`
	LastBatchUnixMs int64 `json:"lastBatchUnixMs"`
	LastStateUnixMs int64 `json:"lastStateReadUnixMs"`
}

func main() {
	ctx := context.Background()
	cfg := config.APIFromEnv()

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

	s := &server{
		store: st,
		delta: deltaRepo,
	}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(cors)

	r.Get("/healthz", s.healthz)
	r.Get("/metrics", s.metrics)
	r.Post("/events/batch", s.postBatchEvents)
	r.Get("/state/{userID}", s.getState)

	log.Printf("api listening on %s", cfg.AppAddr)
	if err := http.ListenAndServe(cfg.AppAddr, r); err != nil {
		log.Fatalf("http server: %v", err)
	}
}

func (s *server) healthz(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("ok")) //nolint:errcheck
}

func (s *server) postBatchEvents(w http.ResponseWriter, r *http.Request) {
	var req batchEventsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.m.batchErrors.Add(1)
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.UserID == "" || req.Clicks <= 0 {
		s.m.batchErrors.Add(1)
		http.Error(w, "userId and positive clicks are required", http.StatusBadRequest)
		return
	}

	if err := s.delta.AddClickDelta(r.Context(), req.UserID, req.Clicks); err != nil {
		s.m.batchErrors.Add(1)
		http.Error(w, "cannot store delta", http.StatusInternalServerError)
		return
	}
	s.m.batchesReceived.Add(1)
	s.m.batchClicksTotal.Add(req.Clicks)
	s.m.lastBatchUnixMs.Store(time.Now().UnixMilli())

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"ok":     true,
		"userId": req.UserID,
		"clicks": req.Clicks,
	})
}

func (s *server) getState(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "userID")
	if userID == "" {
		http.Error(w, "userID is required", http.StatusBadRequest)
		return
	}

	state, err := s.store.GetUserState(r.Context(), userID)
	if err != nil {
		if store.IsNoRows(err) {
			http.Error(w, "user not found", http.StatusNotFound)
			return
		}
		http.Error(w, "cannot fetch user", http.StatusInternalServerError)
		return
	}

	pending, err := s.delta.GetDelta(r.Context(), userID)
	if err != nil {
		http.Error(w, "cannot fetch pending delta", http.StatusInternalServerError)
		return
	}

	resp := stateResponse{
		UserID:          userID,
		CommittedGold:   state.Gold,
		CommittedClicks: state.Clicks,
		PendingGold:     pending.Gold,
		PendingClicks:   pending.Clicks,
		TotalGold:       state.Gold + pending.Gold,
		TotalClicks:     state.Clicks + pending.Clicks,
		Level:           state.Level,
		FarmPlots:       state.FarmPlots,
		UpdatedAt:       state.UpdatedAt,
	}
	s.m.stateReads.Add(1)
	s.m.lastStateReadUnix.Store(time.Now().UnixMilli())

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func (s *server) metrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(apiMetricsResponse{
		BatchesReceived: s.m.batchesReceived.Load(),
		BatchClicks:     s.m.batchClicksTotal.Load(),
		BatchErrors:     s.m.batchErrors.Load(),
		StateReads:      s.m.stateReads.Load(),
		LastBatchUnixMs: s.m.lastBatchUnixMs.Load(),
		LastStateUnixMs: s.m.lastStateReadUnix.Load(),
	})
}

func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET,POST,OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
