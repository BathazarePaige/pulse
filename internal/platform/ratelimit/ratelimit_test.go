package ratelimit

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/dev-marker/pulse/internal/platform/redis/redistest"
)

// a key of its own for each test, so runs never share a bucket.
func bucketKey() string {
	return "test:rate:" + uuid.NewV7().String()
}

// takes asks for n tokens of cost one, one after the other, and counts the yeses.
func takes(t *testing.T, l Limiter, key string, limit Limit, n int) (yes int) {
	t.Helper()
	for range n {
		res, err := l.Take(t.Context(), key, limit, 1)
		if err != nil {
			t.Fatal(err)
		}
		if res.Allowed {
			yes++
		}
	}
	return yes
}

// A full bucket lets a burst through, and then says how long to wait.
func TestBurst(t *testing.T) {
	r, key, limit := NewRedis(redistest.Open(t)), bucketKey(), Limit{Rate: 1, Burst: 10}
	if yes := takes(t, r, key, limit, 15); yes != 10 {
		t.Fatalf("%d of 15 let through, want the burst of 10", yes)
	}
	res, _ := r.Take(t.Context(), key, limit, 1)
	if res.Allowed || res.Left != 0 || res.Wait <= 0 || res.Wait > time.Second {
		t.Fatalf("got %+v, want a refusal that waits under a second", res)
	}
}

// An empty bucket fills again at its rate, and only at its rate.
func TestRefill(t *testing.T) {
	r, key, limit := NewRedis(redistest.Open(t)), bucketKey(), Limit{Rate: 20, Burst: 5}
	takes(t, r, key, limit, 5)
	time.Sleep(260 * time.Millisecond) // five tokens drip back in, and a little
	if yes := takes(t, r, key, limit, 10); yes != 5 {
		t.Fatalf("%d let through after a quarter second at 20 a second, want 5", yes)
	}
}

// A request that costs ten takes ten, or waits until there are ten.
func TestCost(t *testing.T) {
	r, key, limit := NewRedis(redistest.Open(t)), bucketKey(), Limit{Rate: 10, Burst: 25}
	for i, want := range []bool{true, true, false} {
		res, err := r.Take(t.Context(), key, limit, 10)
		if err != nil || res.Allowed != want {
			t.Fatalf("take %d: got %+v (%v), want allowed %v", i+1, res, err, want)
		}
		if !want && (res.Left != 5 || res.Wait < 450*time.Millisecond || res.Wait > 500*time.Millisecond) {
			t.Fatalf("got %+v, want 5 left and half a second to wait for 5 more", res)
		}
	}
}

// Two limiters on one Redis are two gateways: they share the bucket, and
// however many ask at once, it gives out its burst and no more.
func TestShared(t *testing.T) {
	rdb, key, limit := redistest.Open(t), bucketKey(), Limit{Rate: 0.001, Burst: 50}
	gateways := []Limiter{NewRedis(rdb), NewRedis(rdb)}
	var yes atomic.Int64
	var wg sync.WaitGroup
	for i := range 200 {
		wg.Go(func() {
			res, err := gateways[i%2].Take(t.Context(), key, limit, 1)
			if err != nil {
				t.Error(err)
			}
			if res.Allowed {
				yes.Add(1)
			}
		})
	}
	wg.Wait()
	if yes.Load() != 50 {
		t.Fatalf("two gateways let %d through, and the bucket holds 50", yes.Load())
	}
}

// A bucket lives only until it would be full again. Then it's gone from Redis.
func TestExpires(t *testing.T) {
	rdb, key := redistest.Open(t), bucketKey()
	r := NewRedis(rdb)
	res, _ := r.Take(t.Context(), key, Limit{Rate: 10, Burst: 3}, 1)
	if ttl := rdb.PTTL(t.Context(), key).Val(); ttl <= 0 || ttl > res.Full {
		t.Fatalf("the bucket lives %s, and it's full again in %s", ttl, res.Full)
	}
	time.Sleep(res.Full + 20*time.Millisecond)
	if n := rdb.Exists(t.Context(), key).Val(); n != 0 {
		t.Fatal("a full bucket is still in Redis")
	}
}

// The memory limiter does the same sums, on its own clock.
func TestMemory(t *testing.T) {
	m, now := NewMemory(), time.Now()
	m.now = func() time.Time { return now }
	limit := Limit{Rate: 2, Burst: 4}
	if yes := takes(t, m, "k", limit, 6); yes != 4 {
		t.Fatalf("%d let through, want the burst of 4", yes)
	}
	now = now.Add(time.Second)
	if yes := takes(t, m, "k", limit, 6); yes != 2 {
		t.Fatalf("%d let through a second later at 2 a second, want 2", yes)
	}
}
