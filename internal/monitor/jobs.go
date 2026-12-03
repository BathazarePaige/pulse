package monitor

import (
	"context"
	"errors"
	"log/slog"
	"uuid"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/monitor/probe"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/flags"
)

// A Checker does check jobs: one visit to a monitor's address, for one turn.
type Checker struct {
	store  *Store
	prober *probe.Prober
	flags  Flags
	log    *slog.Logger
}

// Flags says whether a code path runs for the calling organization.
// flags.Set is one.
type Flags interface {
	Enabled(ctx context.Context, key string) bool
}

// NewChecker returns a Checker that keeps its results in store, visits with
// prober, and asks flags how.
func NewChecker(store *Store, prober *probe.Prober, flags Flags, log *slog.Logger) *Checker {
	return &Checker{store: store, prober: prober, flags: flags, log: log}
}

// Do runs one check job. ctx works for the job's tenant, so the monitor is read
// behind the row policy, and a job can only ever check a monitor of its own
// tenant. A site that's down is a result, and Do returns nil for it. An error
// means we couldn't do our part.
func (c *Checker) Do(ctx context.Context, e events.Event) error {
	var job monitorv1.CheckJob
	if err := e.Decode(&job); err != nil {
		return err
	}
	id, err := uuid.Parse(job.GetMonitorId())
	if err != nil {
		return err
	}
	due := job.GetDueAt().AsTime()
	m, err := c.store.Monitor(ctx, id)
	switch {
	case errors.Is(err, ErrNotFound), err == nil && m.Paused:
		// Deleted or paused since this turn was claimed: there's nothing to do.
		return nil
	case err != nil:
		return err
	}
	res := c.prober.Check(ctx, probe.Target{
		URL: m.URL, Timeout: m.Timeout, ExpectStatus: m.ExpectedStatus,
		Head: c.flags.Enabled(ctx, flags.HeadChecks),
	})
	_, err = c.store.Record(ctx, m.ID, &due, res)
	switch {
	case errors.Is(err, ErrRecorded):
		// The job came twice, and the first delivery got this far. One result.
		c.log.InfoContext(ctx, "check: this turn has a result already", "monitor", m.ID)
		return nil
	case errors.Is(err, ErrNotFound):
		return nil
	}
	return err
}
