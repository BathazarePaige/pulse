package audit

import (
	"context"
	"crypto/ed25519"
	"errors"
	"log/slog"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/audit/chain"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// A Signer holds the key that signs checkpoints. It comes from the service's
// configuration, never from the database: whoever can rewrite the database
// still can't sign.
type Signer struct {
	key ed25519.PrivateKey
	id  string
}

// NewSigner returns a Signer for key.
func NewSigner(key ed25519.PrivateKey) *Signer {
	return &Signer{key: key, id: authn.KeyID(key.Public().(ed25519.PublicKey))}
}

// Keys is the public half of every key we sign with: what we publish.
func (s *Signer) Keys() map[string]ed25519.PublicKey {
	return map[string]ed25519.PublicKey{s.id: s.key.Public().(ed25519.PublicKey)}
}

// Checkpoint signs the newest entry of the trail of the tenant in ctx, unless
// it's signed already. It checks the entries since the last checkpoint first:
// we never sign a chain that doesn't grow out of the one we signed before.
func (s *Store) Checkpoint(ctx context.Context) (signed bool, err error) {
	err = tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		last, err := lastCheckpoint(ctx, tx, org)
		if err != nil {
			return err
		}
		walk := chain.From(last.Seq, last.Hash)
		if err := s.walk(ctx, tx, org, walk, last.Seq); err != nil {
			return err
		}
		seq, hash := walk.Head()
		if seq == last.Seq {
			return nil // nothing new since the last one
		}
		cp := chain.Checkpoint{Tenant: org.String(), Seq: seq, Hash: hash,
			At: time.Now().UTC().Truncate(time.Microsecond)}
		cp.Sign(s.signer.key, s.signer.id)
		const add = `INSERT INTO checkpoints (tenant_id, seq, hash, signed_at, key_id, signature)
			VALUES ($1, $2, $3, $4, $5, $6)`
		_, err = tx.Exec(ctx, add, org, cp.Seq, cp.Hash, cp.At, cp.KeyID, cp.Signature)
		signed = err == nil
		return err
	})
	return signed, err
}

// lastCheckpoint is the newest checkpoint of a trail, or one for entry zero.
func lastCheckpoint(ctx context.Context, tx pgx.Tx, org uuid.UUID) (chain.Checkpoint, error) {
	cps, err := checkpoints(ctx, tx, org, 0, 1<<62)
	if len(cps) == 0 {
		return chain.Checkpoint{Hash: chain.Genesis}, err
	}
	return cps[len(cps)-1], err
}

// checkpoints is a trail's checkpoints for entries from first to last, oldest first.
func checkpoints(
	ctx context.Context, tx pgx.Tx, org uuid.UUID, first, last int64,
) ([]chain.Checkpoint, error) {
	const list = `SELECT seq, hash, signed_at, key_id, signature FROM checkpoints
		WHERE tenant_id = $1 AND seq BETWEEN $2 AND $3 ORDER BY seq, signed_at`
	rows, err := tx.Query(ctx, list, org, first, last)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp chain.Checkpoint, err error) {
		cp.Tenant = org.String()
		err = row.Scan(&cp.Seq, &cp.Hash, &cp.At, &cp.KeyID, &cp.Signature)
		cp.At = cp.At.UTC()
		return cp, err
	})
}

// Jobs verifies every trail, and signs every trail's head, each on a schedule.
type Jobs struct {
	store *Store
	log   *slog.Logger
}

// NewJobs returns the jobs for store.
func NewJobs(store *Store, log *slog.Logger) *Jobs {
	return &Jobs{store: store, log: log}
}

// Verify walks every organization's trail, every so often. A broken one is
// an ERROR in the log, every time it's found, until somebody looks.
func (j *Jobs) Verify(every time.Duration) func(context.Context) error {
	return j.each(every, func(ctx context.Context, org uuid.UUID) {
		v, err := j.store.Verify(ctx)
		switch {
		case err != nil:
			j.log.WarnContext(ctx, "audit: couldn't verify a trail", "tenant", org, "err", err)
		case !v.Intact:
			j.log.ErrorContext(ctx, "audit: trail broken", "tenant", org,
				"seq", v.BrokenAt, "why", v.Problem)
		default:
			j.log.InfoContext(ctx, "audit: trail verified", "tenant", org, "entries", v.Entries)
		}
	})
}

// Checkpoints signs every organization's newest entry, every so often.
func (j *Jobs) Checkpoints(every time.Duration) func(context.Context) error {
	return j.each(every, func(ctx context.Context, org uuid.UUID) {
		signed, err := j.store.Checkpoint(ctx)
		var broken *chain.Break
		switch {
		case errors.As(err, &broken):
			j.log.ErrorContext(ctx, "audit: trail broken, not signing it", "tenant", org,
				"seq", broken.Seq, "why", broken.Why)
		case err != nil:
			j.log.WarnContext(ctx, "audit: couldn't sign a trail", "tenant", org, "err", err)
		case signed:
			j.log.InfoContext(ctx, "audit: checkpoint signed", "tenant", org)
		}
	})
}

// each runs do for every organization that has a trail, as that
// organization, every so often, until ctx is done.
func (j *Jobs) each(every time.Duration, do func(context.Context, uuid.UUID)) func(context.Context) error {
	return func(ctx context.Context) error {
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-tick.C:
			}
			orgs, err := j.store.trails(ctx)
			if err != nil {
				j.log.WarnContext(ctx, "audit: couldn't list the trails", "err", err)
			}
			for _, org := range orgs {
				in := tenant.With(ctx, org)
				if org == uuid.Nil() {
					in = tenant.Platform(in) // Pulse's own trail is signed and walked like any other
				}
				do(in, org)
			}
		}
	}
}

// trails is every organization that has a trail.
func (s *Store) trails(ctx context.Context) ([]uuid.UUID, error) {
	rows, err := s.db.Query(ctx, `SELECT tenant_id FROM heads ORDER BY tenant_id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}
