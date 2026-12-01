package identity

import (
	"context"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
)

// How many login attempts we count, and for how long.
const (
	loginWindow   = 15 * time.Minute
	maxPerEmail   = 5  // on one account
	maxPerAddress = 20 // from one address, which a whole office can share
)

// Throttle is a Limiter that counts in Redis. Every copy of identity adds to the
// same numbers, so starting more copies doesn't hand out more guesses.
type Throttle struct {
	rdb *redis.Client
	log *slog.Logger
}

// NewThrottle returns a Throttle that keeps its counters in rdb.
func NewThrottle(rdb *redis.Client, log *slog.Logger) *Throttle {
	return &Throttle{rdb: rdb, log: log}
}

func emailKey(email string) string     { return "identity:login:email:" + email }
func addressKey(address string) string { return "identity:login:addr:" + address }

// Attempt counts one login attempt against the email and against the address.
func (t *Throttle) Attempt(ctx context.Context, email, address string) time.Duration {
	return max(t.count(ctx, emailKey(email), maxPerEmail), t.count(ctx, addressKey(address), maxPerAddress))
}

// count adds one to key, and starts its clock if this is the first. Once the
// count is over limit, it returns how long until the key expires.
func (t *Throttle) count(ctx context.Context, key string, limit int64) time.Duration {
	var n *redis.IntCmd
	var left *redis.DurationCmd
	// One transaction: no other attempt can slip in between the three commands.
	_, err := t.rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		n = p.Incr(ctx, key)
		p.ExpireNX(ctx, key, loginWindow)
		left = p.PTTL(ctx, key)
		return nil
	})
	if err != nil {
		// Without Redis we let people log in. Each guess still costs a full hash.
		t.log.WarnContext(ctx, "login throttle is off", "err", err)
		return 0
	}
	if n.Val() <= limit {
		return 0
	}
	return left.Val()
}

// Forgive forgets the attempts against an email, after a login that worked.
func (t *Throttle) Forgive(ctx context.Context, email string) {
	if err := t.rdb.Del(ctx, emailKey(email)).Err(); err != nil {
		t.log.WarnContext(ctx, "login throttle is off", "err", err)
	}
}
