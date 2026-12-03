package monitor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
	"uuid"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/monitor/probe"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/flags"
	"github.com/dev-marker/pulse/internal/platform/quota"
	"github.com/dev-marker/pulse/internal/platform/tenant"
	"github.com/dev-marker/pulse/internal/platform/usage"
)

// A Checker does check jobs: one visit to a monitor's address, for one turn.
type Checker struct {
	store  *Store
	prober *probe.Prober
	flags  Flags
	quota  Quota
	log    *slog.Logger
}

// Flags says whether a code path runs for the calling organization.
// flags.Set is one.
type Flags interface {
	Enabled(ctx context.Context, key string) bool
}

// A Quota takes one unit of an organization's quota. quota.Quota is one.
type Quota interface {
	Take(ctx context.Context, org uuid.UUID, meter string) (quota.Answer, error)
}

// NewChecker returns a Checker that keeps its results in store, visits with
// prober, asks flags how, and takes each check from the organization's quota.
func NewChecker(store *Store, prober *probe.Prober, flags Flags, quota Quota, log *slog.Logger) *Checker {
	return &Checker{store: store, prober: prober, flags: flags, quota: quota, log: log}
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
	// Every scheduled check is one of the organization's checks, taken first.
	if ok, err := c.take(ctx, m.ID, due); !ok || err != nil {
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

// take takes one of the organization's checks for this turn. When the period's
// checks are used up, the turn is recorded as skipped, and take says no.
func (c *Checker) take(ctx context.Context, monitorID uuid.UUID, due time.Time) (bool, error) {
	org, _ := tenant.From(ctx)
	got, err := c.quota.Take(ctx, org, usage.Checks)
	switch {
	case err != nil:
		// Without Redis we check anyway: our outage isn't the customer's.
		c.log.WarnContext(ctx, "quota: can't take a check, checking anyway", "err", err)
		return true, nil
	case !got.Known || got.Taken:
		return true, nil
	}
	why := fmt.Sprintf("skipped: all %d checks are used", got.Included)
	return false, c.store.Skip(ctx, monitorID, due, why)
}
