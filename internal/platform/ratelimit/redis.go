package ratelimit

import (
	"context"
	_ "embed"
	"time"

	"github.com/redis/go-redis/v9"
)

//go:embed bucket.lua
var bucketLua string

var script = redis.NewScript(bucketLua)

// Redis keeps its buckets in Redis, so every copy of a service takes from
// the same ones.
type Redis struct {
	rdb *redis.Client
}

// quick is the longest a bucket may take to answer.
const quick = 100 * time.Millisecond

// Quick is how a Redis client for buckets should be: a bucket that doesn't
// answer at once is no bucket, so it never tries a command or a dial twice,
// and it waits a tenth of a second at most.
func Quick(o *redis.Options) {
	o.MaxRetries, o.DialerRetries = -1, 1
	o.DialTimeout, o.ReadTimeout, o.WriteTimeout = quick, quick, quick
}

// NewRedis returns a Limiter that keeps its buckets in rdb.
func NewRedis(rdb *redis.Client) *Redis {
	return &Redis{rdb: rdb}
}

func (r *Redis) Take(ctx context.Context, key string, limit Limit, cost int64) (Result, error) {
	res, err := script.Run(ctx, r.rdb, []string{key}, limit.Rate, limit.Burst, cost).Int64Slice()
	if err != nil {
		return Result{}, err
	}
	return Result{
		Allowed: res[0] == 1, Left: res[1],
		Wait: time.Duration(res[2]) * time.Millisecond, Full: time.Duration(res[3]) * time.Millisecond,
	}, nil
}
