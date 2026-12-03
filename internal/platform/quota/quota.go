// Package quota is how a service takes a unit of an organization's quota
// before it does something we count. It's one step in Redis: well under a
// millisecond, and it never says yes twice for the last unit.
package quota

import (
	"context"
	_ "embed"
	"time"
	"uuid"

	"github.com/redis/go-redis/v9"
)

// Key is where an organization's quota for one meter lives. Metering writes
// the period and its allowance there, and every take adds to it.
func Key(meter string, org uuid.UUID) string {
	return "metering:quota:" + meter + ":" + org.String()
}

// An Answer is what the quota said.
type Answer struct {
	Known    bool  // metering has told Redis this period's allowance
	Taken    bool  // the unit is ours: go ahead
	Used     int64 // units taken this period, this one included
	Included int64 // what the period includes
}

// Quota takes units of organizations' quotas, in Redis.
type Quota struct {
	rdb *redis.Client
}

// New returns a Quota that keeps its counters in rdb.
func New(rdb *redis.Client) *Quota {
	return &Quota{rdb: rdb}
}

// A State is an organization's quota for one meter, as Redis has it.
type State struct {
	Start    int64 `redis:"start"` // the period, in Unix seconds
	Ends     int64 `redis:"ends"`
	Included int64 `redis:"included"`
	Hard     bool  `redis:"hard"` // past included, the answer is no
	Used     int64 `redis:"used"`
}

// Read returns org's quota for meter, and whether Redis knows it at all.
func (q *Quota) Read(ctx context.Context, org uuid.UUID, meter string) (State, bool, error) {
	var s State
	err := q.rdb.HMGet(ctx, Key(meter, org), "start", "ends", "included", "hard", "used").Scan(&s)
	return s, s.Ends > 0, err
}

//go:embed take.lua
var takeLua string

var take = redis.NewScript(takeLua)

// Take takes one unit of meter for org, if it fits. A quota Redis doesn't
// know takes nothing, and isn't an error: the caller decides what it means.
func (q *Quota) Take(ctx context.Context, org uuid.UUID, meter string) (Answer, error) {
	keys := []string{Key(meter, org)}
	res, err := take.Run(ctx, q.rdb, keys, time.Now().Unix()).Int64Slice()
	if err != nil {
		return Answer{}, err
	}
	return Answer{Known: res[0] >= 0, Taken: res[0] == 1, Used: res[1], Included: res[2]}, nil
}
