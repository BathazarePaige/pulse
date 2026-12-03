// Package redis opens a service's connection to Redis: counters and short-lived
// state, and nothing that can't be rebuilt.
package redis

import (
	"context"
	"fmt"

	"github.com/redis/go-redis/v9"
)

// Open connects to the Redis at url, and checks that it answers. tune can
// change the client's options first, like how long it waits.
func Open(ctx context.Context, url string, tune ...func(*redis.Options)) (*redis.Client, error) {
	opts, err := redis.ParseURL(url)
	if err != nil {
		return nil, fmt.Errorf("redis url: %w", err)
	}
	for _, t := range tune {
		t(opts)
	}
	client := redis.NewClient(opts)
	if err := client.Ping(ctx).Err(); err != nil {
		client.Close()
		return nil, fmt.Errorf("redis: %w", err)
	}
	return client, nil
}
