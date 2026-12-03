package quota

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/redis/go-redis/v9"

	"github.com/dev-marker/pulse/internal/platform/redis/redistest"
)

// give gives org a quota of included checks, for a period that ends in an
// hour, the way metering writes it.
func give(t *testing.T, rdb *redis.Client, org uuid.UUID, included int64, hard bool) {
	t.Helper()
	now, flag := time.Now().Unix(), "0"
	if hard {
		flag = "1"
	}
	key := Key("checks", org)
	err := rdb.HSet(t.Context(), key, "start", now, "ends", now+3600, "included", included,
		"hard", flag, "used", 0).Err()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rdb.Del(t.Context(), key) })
}

// takeAll has 200 probers take one check each, at the same moment, and
// returns how many got one.
func takeAll(t *testing.T, q *Quota, org uuid.UUID) int64 {
	var taken atomic.Int64
	var wg sync.WaitGroup
	for range 200 {
		wg.Go(func() {
			got, err := q.Take(t.Context(), org, "checks")
			if err != nil {
				t.Error(err)
			}
			if got.Taken {
				taken.Add(1)
			}
		})
	}
	wg.Wait()
	return taken.Load()
}

// However many take at once, a hard limit of fifty gives out fifty.
func TestHardLimitUnderLoad(t *testing.T) {
	rdb := redistest.Open(t)
	org := uuid.NewV7()
	give(t, rdb, org, 50, true)
	if n := takeAll(t, New(rdb), org); n != 50 {
		t.Fatalf("%d checks taken, and the period includes 50", n)
	}
}

// One decision, one round trip: what a check waits for before it starts.
func BenchmarkTake(b *testing.B) {
	rdb := redistest.Open(b)
	q, org := New(rdb), uuid.NewV7()
	now := time.Now().Unix()
	key := Key("checks", org)
	rdb.HSet(b.Context(), key, "start", now, "ends", now+3600, "included", 1<<40, "hard", "1", "used", 0)
	defer rdb.Del(b.Context(), key)
	for b.Loop() {
		if _, err := q.Take(b.Context(), org, "checks"); err != nil {
			b.Fatal(err)
		}
	}
}

// A soft limit says yes past what's included, and counts every one.
func TestSoftLimitKeepsCounting(t *testing.T) {
	rdb := redistest.Open(t)
	org := uuid.NewV7()
	give(t, rdb, org, 50, false)
	q := New(rdb)
	if n := takeAll(t, q, org); n != 200 {
		t.Fatalf("%d checks taken of 200, want every one", n)
	}
	if got, err := q.Take(t.Context(), org, "checks"); err != nil || got.Used != 201 {
		t.Fatalf("got %+v, %v, want 201 used", got, err)
	}
}

// A quota Redis doesn't know takes nothing, and says so.
func TestUnknownQuota(t *testing.T) {
	got, err := New(redistest.Open(t)).Take(t.Context(), uuid.NewV7(), "checks")
	if err != nil || got.Known || got.Taken {
		t.Fatalf("got %+v, %v, want nothing known", got, err)
	}
}
