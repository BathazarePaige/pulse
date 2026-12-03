// Package redistest gives integration tests the Compose Redis.
package redistest

import (
	"testing"

	goredis "github.com/redis/go-redis/v9"

	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/redis"
)

// Open returns a client for the Redis that Compose runs. Without Redis it skips
// the test, and says why.
func Open(t testing.TB) *goredis.Client {
	t.Helper()
	cfg, err := config.Load("test", "", func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	client, err := redis.Open(t.Context(), cfg.RedisURL)
	if err != nil {
		t.Skip("no Redis on localhost:6379, make up starts one")
	}
	t.Cleanup(func() { client.Close() })
	return client
}
