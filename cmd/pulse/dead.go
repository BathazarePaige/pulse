package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// dead lists the jobs that our workers gave up on. With -replay, it sends every
// one of them back to its queue.
func dead(args []string) error {
	flags := flag.NewFlagSet("dead", flag.ContinueOnError)
	replay := flags.Bool("replay", false, "send the parked jobs back to their queues")
	if err := flags.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load("pulse", "", os.Getenv)
	if err != nil {
		return err
	}
	bus, err := events.Connect(cfg.NATSURL, "pulse", slog.New(slog.DiscardHandler))
	if err != nil {
		return err
	}
	defer bus.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	parked, err := bus.Parked(ctx)
	if err != nil {
		return err
	}
	for _, p := range parked {
		if *replay {
			if err := bus.Replay(ctx, p.Seq); err != nil {
				return err
			}
			fmt.Printf("%4d  sent back to %s\n", p.Seq, p.Subject)
			continue
		}
		reason := p.Reason
		if len(reason) > 64 {
			reason = reason[:63] + "…"
		}
		at := p.ParkedAt.Format(time.TimeOnly)
		fmt.Printf("%4d  %s  %s  %d tries  %s\n", p.Seq, at, p.Subject, p.Tries, reason)
	}
	if !*replay {
		fmt.Printf("%d parked\n", len(parked))
	}
	return nil
}
