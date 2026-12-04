package main

import (
	"context"
	"fmt"
	"os"

	"github.com/dev-marker/pulse/internal/billing"
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/postgres"
)

// standing has billing announce where every subscription stands, once: the
// opening balance for a service that starts keeping their history today.
func standing(ctx context.Context) error {
	cfg, err := config.Load("billing", "", os.Getenv)
	if err != nil {
		return err
	}
	db, err := postgres.Open(ctx, cfg.DatabaseURL, "pulse")
	if err != nil {
		return err
	}
	defer db.Close()
	n, err := billing.NewStore(db, 0, 0).Stand(ctx)
	fmt.Printf("billing announced where %d subscriptions stand\n", n)
	return err
}
