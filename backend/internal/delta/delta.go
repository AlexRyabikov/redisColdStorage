package delta

import (
	"context"
	"fmt"
	"strconv"

	"github.com/redis/go-redis/v9"
)

const dirtyUsersKey = "dirty_users"

type Delta struct {
	UserID string
	Gold   int64
	Clicks int64
}

type Repo struct {
	client *redis.Client
}

func New(addr string) *Repo {
	return &Repo{
		client: redis.NewClient(&redis.Options{
			Addr: addr,
		}),
	}
}

func (r *Repo) Close() error {
	return r.client.Close()
}

func (r *Repo) Ping(ctx context.Context) error {
	return r.client.Ping(ctx).Err()
}

func (r *Repo) AddClickDelta(ctx context.Context, userID string, clicks int64) error {
	if clicks <= 0 {
		return nil
	}

	key := deltaKey(userID)
	pipe := r.client.Pipeline()
	pipe.HIncrBy(ctx, key, "clicks", clicks)
	pipe.HIncrBy(ctx, key, "gold", clicks)
	pipe.SAdd(ctx, dirtyUsersKey, userID)
	_, err := pipe.Exec(ctx)
	if err != nil {
		return fmt.Errorf("add delta: %w", err)
	}

	return nil
}

func (r *Repo) GetDelta(ctx context.Context, userID string) (Delta, error) {
	values, err := r.client.HMGet(ctx, deltaKey(userID), "gold", "clicks").Result()
	if err != nil {
		return Delta{}, fmt.Errorf("hmget: %w", err)
	}

	return Delta{
		UserID: userID,
		Gold:   parseRedisInt(values[0]),
		Clicks: parseRedisInt(values[1]),
	}, nil
}

func (r *Repo) TakeDirtyUsers(ctx context.Context, batchSize int64) ([]string, error) {
	users, err := r.client.SRandMemberN(ctx, dirtyUsersKey, batchSize).Result()
	if err != nil {
		return nil, fmt.Errorf("srandmember: %w", err)
	}
	return users, nil
}

func (r *Repo) GetDeltas(ctx context.Context, userIDs []string) ([]Delta, error) {
	if len(userIDs) == 0 {
		return nil, nil
	}

	pipe := r.client.Pipeline()
	cmds := make([]*redis.SliceCmd, 0, len(userIDs))
	for _, userID := range userIDs {
		cmds = append(cmds, pipe.HMGet(ctx, deltaKey(userID), "gold", "clicks"))
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, fmt.Errorf("hmget pipeline: %w", err)
	}

	result := make([]Delta, 0, len(userIDs))
	for i, cmd := range cmds {
		values, err := cmd.Result()
		if err != nil {
			return nil, fmt.Errorf("hmget result: %w", err)
		}

		d := Delta{
			UserID: userIDs[i],
			Gold:   parseRedisInt(values[0]),
			Clicks: parseRedisInt(values[1]),
		}
		if d.Gold == 0 && d.Clicks == 0 {
			continue
		}
		result = append(result, d)
	}

	return result, nil
}

func (r *Repo) AckApplied(ctx context.Context, applied []Delta) error {
	if len(applied) == 0 {
		return nil
	}

	pipe := r.client.Pipeline()
	for _, d := range applied {
		key := deltaKey(d.UserID)
		pipe.HIncrBy(ctx, key, "gold", -d.Gold)
		pipe.HIncrBy(ctx, key, "clicks", -d.Clicks)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("decrement applied deltas: %w", err)
	}

	for _, d := range applied {
		const cleanupScript = `
local hash = KEYS[1]
local setKey = KEYS[2]
local userID = ARGV[1]
local gold = tonumber(redis.call("HGET", hash, "gold") or "0")
local clicks = tonumber(redis.call("HGET", hash, "clicks") or "0")
if gold == 0 and clicks == 0 then
  redis.call("SREM", setKey, userID)
  redis.call("DEL", hash)
  return 1
end
return 0
`
		if err := r.client.Eval(ctx, cleanupScript, []string{deltaKey(d.UserID), dirtyUsersKey}, d.UserID).Err(); err != nil {
			return fmt.Errorf("cleanup delta key for %s: %w", d.UserID, err)
		}
	}

	return nil
}

func deltaKey(userID string) string {
	return "delta:" + userID
}

func parseRedisInt(value any) int64 {
	switch v := value.(type) {
	case nil:
		return 0
	case string:
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return 0
		}
		return n
	default:
		return 0
	}
}
