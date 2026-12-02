package identity

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

// ErrNotStashed means a value was never put away, was taken already, or ran out of time.
var ErrNotStashed = errors.New("that took too long, or was used already: start again")

// A Stash keeps a small value for a few minutes: a login that's waiting for its
// code, or a browser that's away at an identity provider. Losing one costs
// somebody a second try and nothing else, so it lives in Redis.
type Stash struct {
	rdb *redis.Client
}

// NewStash returns a Stash that keeps its values in rdb.
func NewStash(rdb *redis.Client) *Stash {
	return &Stash{rdb: rdb}
}

// stashKey names a value by the SHA-256 of the token somebody holds for it. So
// a copy of Redis is as useless to a thief as a copy of our sessions table.
func stashKey(what, token string) string {
	return "identity:" + what + ":" + hex.EncodeToString(hashToken(token))
}

// Put keeps v under key, as JSON, until ttl has passed.
func (s *Stash) Put(ctx context.Context, key string, v any, ttl time.Duration) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.rdb.Set(ctx, key, data, ttl).Err()
}

// Get reads the value under key into v, or returns ErrNotStashed.
func (s *Stash) Get(ctx context.Context, key string, v any) error {
	return unstash(s.rdb.Get(ctx, key), v)
}

// Take is Get and delete in one command. Whatever it returns, it returns once.
func (s *Stash) Take(ctx context.Context, key string, v any) error {
	return unstash(s.rdb.GetDel(ctx, key), v)
}

// Drop forgets the value under key.
func (s *Stash) Drop(ctx context.Context, key string) error {
	return s.rdb.Del(ctx, key).Err()
}

func unstash(cmd *redis.StringCmd, v any) error {
	data, err := cmd.Bytes()
	if errors.Is(err, redis.Nil) {
		return ErrNotStashed
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}
