package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type UserState struct {
	UserID    string          `json:"userId"`
	Gold      int64           `json:"gold"`
	Clicks    int64           `json:"clicks"`
	Level     int             `json:"level"`
	Upgrades  json.RawMessage `json:"upgrades"`
	FarmPlots int             `json:"farmPlots"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

type DeltaRow struct {
	UserID      string
	GoldDelta   int64
	ClicksDelta int64
}

type Store struct {
	pool *pgxpool.Pool
}

func New(ctx context.Context, databaseURL string) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("create pg pool: %w", err)
	}

	if err := pool.Ping(ctx); err != nil {
		return nil, fmt.Errorf("ping pg: %w", err)
	}

	return &Store{pool: pool}, nil
}

func (s *Store) Close() {
	s.pool.Close()
}

func (s *Store) EnsureUser(ctx context.Context, userID string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO users (user_id)
		VALUES ($1)
		ON CONFLICT (user_id) DO NOTHING
	`, userID)
	return err
}

func (s *Store) GetUserState(ctx context.Context, userID string) (UserState, error) {
	if err := s.EnsureUser(ctx, userID); err != nil {
		return UserState{}, err
	}

	var state UserState
	err := s.pool.QueryRow(ctx, `
		SELECT user_id, gold, clicks, level, upgrades, farm_plots, updated_at
		FROM users
		WHERE user_id = $1
	`, userID).Scan(&state.UserID, &state.Gold, &state.Clicks, &state.Level, &state.Upgrades, &state.FarmPlots, &state.UpdatedAt)
	if err != nil {
		return UserState{}, err
	}

	return state, nil
}

func (s *Store) ApplyDeltas(ctx context.Context, rows []DeltaRow) error {
	if len(rows) == 0 {
		return nil
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	for _, row := range rows {
		_, err := tx.Exec(ctx, `
			INSERT INTO users (user_id)
			VALUES ($1)
			ON CONFLICT (user_id) DO NOTHING
		`, row.UserID)
		if err != nil {
			return fmt.Errorf("ensure user %s: %w", row.UserID, err)
		}
	}

	args := make([]any, 0, len(rows)*3)
	valueParts := make([]string, 0, len(rows))
	for i, row := range rows {
		idx := i * 3
		valueParts = append(valueParts, fmt.Sprintf("($%d::text, $%d::bigint, $%d::bigint)", idx+1, idx+2, idx+3))
		args = append(args, row.UserID, row.GoldDelta, row.ClicksDelta)
	}

	query := `
		UPDATE users AS u
		SET gold = u.gold + v.gold_delta,
		    clicks = u.clicks + v.clicks_delta,
		    updated_at = NOW()
		FROM (
			VALUES ` + strings.Join(valueParts, ",") + `
		) AS v(user_id, gold_delta, clicks_delta)
		WHERE u.user_id = v.user_id
	`

	_, err = tx.Exec(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("apply deltas: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}

	return nil
}

func IsNoRows(err error) bool {
	return errors.Is(err, pgx.ErrNoRows)
}
