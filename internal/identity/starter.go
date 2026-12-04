package identity

import (
	"context"
	"errors"
	"log/slog"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"

	"github.com/dev-marker/pulse/internal/identity/db"
	"github.com/dev-marker/pulse/internal/platform/telemetry"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// The workflows a row in workflow_starts can ask for.
const (
	onboarding  = "onboarding"
	offboarding = "offboarding"
	erase       = "erasure"
	copies      = "export"
)

// Lifetimes is how long a tenant's workflows give things. It's configuration:
// production says an hour and thirty days, and a demo says seconds.
type Lifetimes struct {
	Deadline time.Duration // how long each step of a setup may take, retries and all
	Grace    time.Duration // how long a closed organization is kept
	Export   time.Duration // how long the link to a copy works
}

// Starter starts the workflows identity has decided on. A decision is a row,
// written in the same transaction as the sign-up or the closing it's about,
// so a crash can't lose it. The starter tries until Temporal has it, and the
// workflow's ID makes a second start of the same one a no-op.
type Starter struct {
	store *PostgresStore
	flows client.Client
	life  Lifetimes
	log   *slog.Logger
}

// NewStarter returns a starter. Run it with server.Go.
func NewStarter(store *PostgresStore, flows client.Client, life Lifetimes, log *slog.Logger) *Starter {
	return &Starter{store: store, flows: flows, life: life, log: log}
}

// Run starts what's due, once a second, until ctx ends.
func (s *Starter) Run(ctx context.Context) error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		if err := s.Round(ctx); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "starter: round failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// Round starts every workflow that's due. One that doesn't start waits a
// little longer each time, at most a minute, and is never given up on.
func (s *Starter) Round(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.store.db, func(tx pgx.Tx) error {
		q := s.store.q.WithTx(tx)
		due, err := q.ClaimWorkflowStarts(ctx, 10)
		if err != nil {
			return err
		}
		for _, row := range due {
			// The workflow joins the trace of the request that asked for it.
			err := s.start(telemetry.Resume(ctx, row.Trace), row)
			if err == nil {
				if err := q.DeleteWorkflowStart(ctx, row.ID); err != nil {
					return err
				}
				continue
			}
			wait := min(time.Second<<min(row.Attempts, 6), time.Minute)
			s.log.WarnContext(ctx, "starter: not started yet", "workflow", row.Workflow,
				"organization", row.OrganizationID, "again_in", wait.String(), "err", err)
			err = q.RetryWorkflowStart(ctx, db.RetryWorkflowStartParams{
				ID: row.ID, DueAt: time.Now().Add(wait), Error: err.Error(),
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// start starts one workflow. One that's running already counts as started.
func (s *Starter) start(ctx context.Context, row db.WorkflowStart) error {
	if row.Workflow == erase {
		// An erasure is given the organization's ID and nothing else. It runs
		// once, and only a failed one may run again.
		opts := client.StartWorkflowOptions{
			ID: tenancy.ErasureID(row.OrganizationID), TaskQueue: tenancy.Queue,
			WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE_FAILED_ONLY,
		}
		_, err := s.flows.ExecuteWorkflow(ctx, opts, Erasure, row.OrganizationID)
		if started := new(serviceerror.WorkflowExecutionAlreadyStarted); errors.As(err, &started) {
			return nil
		}
		return err
	}
	if row.Workflow == copies {
		// A copy is given where its files go, and who asked: never a row of data.
		x, err := s.store.exportOf(ctx, row.OrganizationID, s.life.Export)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // it's running already
		}
		if err != nil {
			return err
		}
		opts := client.StartWorkflowOptions{ID: tenancy.ExportID(x.Org, x.ID), TaskQueue: tenancy.Queue}
		_, err = s.flows.ExecuteWorkflow(ctx, opts, Export, x)
		if started := new(serviceerror.WorkflowExecutionAlreadyStarted); errors.As(err, &started) {
			return nil
		}
		return err
	}
	org, err := s.store.Org(ctx, row.OrganizationID)
	if err != nil {
		return err
	}
	opts := client.StartWorkflowOptions{TaskQueue: tenancy.Queue}
	var args []any
	switch row.Workflow {
	case onboarding:
		// One setup per organization, ever.
		opts.ID = tenancy.OnboardingID(org.ID)
		opts.WorkflowIDReusePolicy = enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE
		args = []any{Onboarding, org, s.life.Deadline}
	case offboarding:
		// One closing at a time. Brought back and closed again is a new one.
		opts.ID = tenancy.OffboardingID(org.ID)
		args = []any{Offboarding, org, row.Reason, s.life.Grace}
	}
	_, err = s.flows.ExecuteWorkflow(ctx, opts, args[0], args[1:]...)
	if started := new(serviceerror.WorkflowExecutionAlreadyStarted); errors.As(err, &started) {
		return nil
	}
	return err
}

// Org returns what every step of a tenant's workflows is given: the
// organization, and its first owner.
func (s *PostgresStore) Org(ctx context.Context, id uuid.UUID) (tenancy.Org, error) {
	org := tenancy.Org{ID: id}
	err := tenant.InTx(tenant.With(ctx, id), s.db, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		row, err := q.GetOrganization(ctx, id)
		if err != nil {
			return err
		}
		org.Name, org.Slug = row.Name, row.Slug
		owner, err := q.GetOwner(ctx, id)
		if err != nil {
			return err
		}
		org.Owner, org.Email = *owner.UserID, owner.Email
		return nil
	})
	return org, err
}
