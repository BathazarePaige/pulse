package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
	"uuid"

	"github.com/dev-marker/pulse/internal/monitor"
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

// backfill ships the checks monitor stored before analytics existed, a batch
// at a time, from where it stopped last time, up to where the live shipment
// began. Ctrl-C stops it between two batches, or in the middle of one.
func backfill(_ []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.Load("monitor", "", os.Getenv)
	if err != nil {
		return err
	}
	db, err := postgres.Open(ctx, cfg.DatabaseURL, "pulse")
	if err != nil {
		return err
	}
	defer db.Close()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	bus, err := events.Connect(cfg.NATSURL, "pulse", log)
	if err != nil {
		return err
	}
	defer bus.Close()
	ship := monitor.NewShipper(db, bus, log)
	start, total := time.Now(), 0
	for batches := 1; ; batches++ {
		n, err := ship.Ship(ctx, "history")
		total += n
		if ctx.Err() != nil {
			fmt.Printf("stopped after %d checks: the next run carries on from %s\n", total, reached(ctx, db))
			return nil
		}
		if err != nil {
			return err
		}
		if n == 0 {
			fmt.Printf("history: done, %d checks in %s\n", total, time.Since(start).Round(time.Millisecond))
			return nil
		}
		if batches%25 == 0 {
			fmt.Printf("history: %8d checks shipped, up to %s\n", total, reached(ctx, db))
		}
	}
}

// reached is the time of the last check history has shipped: a UUIDv7 starts
// with the milliseconds it was made at.
func reached(ctx context.Context, db *pgxpool.Pool) string {
	var after uuid.UUID
	const last = "SELECT after FROM shipping WHERE name = 'history'"
	if err := db.QueryRow(context.WithoutCancel(ctx), last).Scan(&after); err != nil {
		return err.Error()
	}
	ms := binary.BigEndian.Uint64(append([]byte{0, 0}, after[:6]...))
	return time.UnixMilli(int64(ms)).UTC().Format("2006-01-02 15:04")
}
