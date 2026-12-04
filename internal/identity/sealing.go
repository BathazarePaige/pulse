package identity

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/workflow"

	"github.com/dev-marker/pulse/internal/platform/crypt"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// patient is how a step that works through many rows runs: tried until it
// works, like every step of closing, and ten minutes a try, because a big
// organization has a lot of rows. It tells us it's alive between batches.
var patient = workflow.ActivityOptions{
	StartToCloseTimeout: 10 * time.Minute,
	HeartbeatTimeout:    time.Minute,
	RetryPolicy:         forever.RetryPolicy,
}

// page is how many organizations one run of Seal takes before it continues
// as a new one, so no history grows long.
const page = 100

// Seal moves secrets onto their newest data key, in every service that seals
// any: out of plaintext the first time, and off an older key after a
// rotation. People's own secrets go first, then the organizations, a page at
// a time. Every step finds what's left in the data, so a run that's stopped
// is finished by the next one. It returns how many secrets it sealed.
func Seal(ctx workflow.Context, run tenancy.SealRun) (int, error) {
	ctx = workflow.WithActivityOptions(ctx, patient)
	done, orgs := run.Done, run.Orgs
	if len(orgs) == 0 {
		if run.After == uuid.Nil() {
			var n int
			if err := do(ctx, tenancy.SealPeople, &n); err != nil {
				return done, err
			}
			done += n
		}
		if err := do(ctx, tenancy.Organizations, &orgs, run.After, page); err != nil {
			return done, err
		}
	}
	var sealing []workflow.Future
	for _, org := range orgs {
		for _, step := range tenancy.Sealers {
			sealing = append(sealing, start(ctx, step, org))
		}
	}
	for _, f := range sealing {
		var n int
		if err := f.Get(ctx, &n); err != nil {
			return done, err
		}
		done += n
	}
	if len(run.Orgs) == 0 && len(orgs) == page {
		next := tenancy.SealRun{After: orgs[len(orgs)-1], Done: done}
		return done, workflow.NewContinueAsNewError(ctx, Seal, next)
	}
	return done, nil
}

// Organizations is a page of organizations after one, in order: their IDs
// only. An erased one has nothing left to seal.
func (s *Steps) Organizations(ctx context.Context, after uuid.UUID, n int) ([]uuid.UUID, error) {
	const list = `SELECT id FROM organizations WHERE id > $1 AND state <> 'erased' ORDER BY id LIMIT $2`
	rows, _ := s.store.db.Query(ctx, list, after, n)
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// Reportable is a page of organizations after one, in order, that get a
// weekly report: the active ones. A suspended one's monitors are off the
// schedule, and a closed one has nobody to tell.
func (s *Steps) Reportable(ctx context.Context, after uuid.UUID, n int) ([]uuid.UUID, error) {
	const list = `SELECT id FROM organizations WHERE id > $1 AND state = 'active' ORDER BY id LIMIT $2`
	rows, _ := s.store.db.Query(ctx, list, after, n)
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// Seal moves an organization's single sign-on secret onto its newest key.
func (s *Steps) Seal(ctx context.Context, org uuid.UUID) (int, error) {
	return s.store.SealSSO(ctx, org)
}

// SealPeople moves every second factor onto Pulse's newest key.
func (s *Steps) SealPeople(ctx context.Context) (int, error) {
	return s.store.SealPeople(ctx)
}

// SealSSO moves an organization's client secret onto its newest data key.
func (s *PostgresStore) SealSSO(ctx context.Context, org uuid.UUID) (int, error) {
	newest, err := s.keys.Newest(ctx, org)
	if err != nil {
		return 0, err
	}
	n := 0
	err = tenant.InTx(tenant.With(ctx, org), s.db, func(tx pgx.Tx) error {
		var sealed string
		const find = `SELECT client_secret_sealed FROM sso_connections
			WHERE tenant_id = $1 AND NOT starts_with(client_secret_sealed, $2) FOR UPDATE`
		err := tx.QueryRow(ctx, find, org, crypt.Prefix(newest)).Scan(&sealed)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		secret, err := s.keys.Open(ctx, clientSecretOf(org), sealed)
		if err != nil {
			return err
		}
		out, err := s.keys.Seal(ctx, clientSecretOf(org), secret)
		if err != nil {
			return err
		}
		const set = "UPDATE sso_connections SET client_secret_sealed = $2 WHERE tenant_id = $1"
		_, err = tx.Exec(ctx, set, org, out)
		n = 1
		return err
	})
	return n, err
}

// SealPeople moves people's second factors onto Pulse's newest data key, a
// hundred at a time, each batch in a short transaction of its own.
func (s *PostgresStore) SealPeople(ctx context.Context) (int, error) {
	newest, err := s.keys.Newest(ctx, crypt.Platform)
	if err != nil {
		return 0, err
	}
	total := 0
	for {
		n := 0
		err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
			const find = `SELECT user_id, secret_sealed FROM totp_secrets
				WHERE NOT starts_with(secret_sealed, $1) ORDER BY user_id LIMIT 100 FOR UPDATE`
			rows, _ := tx.Query(ctx, find, crypt.Prefix(newest))
			type row struct {
				User   uuid.UUID
				Sealed string
			}
			all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
			if err != nil {
				return err
			}
			for _, r := range all {
				secret, err := s.keys.Open(ctx, totpSecretOf(r.User), r.Sealed)
				if err != nil {
					return err
				}
				out, err := s.keys.Seal(ctx, totpSecretOf(r.User), secret)
				if err != nil {
					return err
				}
				const set = "UPDATE totp_secrets SET secret_sealed = $2 WHERE user_id = $1"
				if _, err := tx.Exec(ctx, set, r.User, out); err != nil {
					return err
				}
			}
			n = len(all)
			return nil
		})
		total += n
		if err != nil || n < 100 {
			return total, err
		}
	}
}

// start runs a step like do, without waiting for it: its future does.
func start(ctx workflow.Context, step tenancy.Step, args ...any) workflow.Future {
	ctx = workflow.WithTaskQueue(ctx, step.Queue)
	return workflow.ExecuteActivity(ctx, step.Name, args...)
}
