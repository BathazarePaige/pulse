package audit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/audit/chain"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// A Verdict is what walking a trail found.
type Verdict struct {
	Intact      bool
	Entries     int64  // checked before the walk ended
	BrokenAt    int64  // the first entry that isn't true
	Problem     string // and why
	Checkpoints int64  // signatures that agreed
}

// Verify walks the whole trail of the tenant in ctx: every checkpoint's
// signature, every entry's hash and link, each checkpoint against the entry
// it signed, and the head against the last entry.
func (s *Store) Verify(ctx context.Context) (Verdict, error) {
	var walk *chain.Walk
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		cps, err := checkpoints(ctx, tx, org, 1, math.MaxInt64)
		if err != nil {
			return err
		}
		// The walk exists before anything can break, so a verdict can always count it.
		walk = chain.NewWalk(cps...)
		for _, cp := range cps {
			if err := cp.Verify(s.signer.Keys()); err != nil {
				return &chain.Break{Seq: cp.Seq, Why: err.Error()}
			}
		}
		if err := s.walk(ctx, tx, org, walk, 0); err != nil {
			return err
		}
		if err := walk.Done(); err != nil {
			return err
		}
		return s.head(ctx, tx, org, walk)
	})
	var broken *chain.Break
	switch {
	case errors.As(err, &broken):
		return Verdict{Entries: walk.Entries, BrokenAt: broken.Seq, Problem: broken.Why}, nil
	case err != nil:
		return Verdict{}, err
	}
	return Verdict{Intact: true, Entries: walk.Entries, Checkpoints: walk.Signed}, nil
}

// walk gives w the trail's entries after the one numbered after, in order.
func (s *Store) walk(ctx context.Context, tx pgx.Tx, org uuid.UUID, w *chain.Walk, after int64) error {
	const links = `SELECT seq, prev_hash, hash, body FROM entries
		WHERE tenant_id = $1 AND seq > $2 ORDER BY seq`
	rows, err := tx.Query(ctx, links, org, after)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var l chain.Link
		if err := rows.Scan(&l.Seq, &l.Prev, &l.Hash, &l.Entry); err != nil {
			return err
		}
		if err := w.Next(l); err != nil {
			return err
		}
	}
	return rows.Err()
}

// head checks that the trail ends where its head says: an entry taken off
// the end leaves the head pointing past it.
func (s *Store) head(ctx context.Context, tx pgx.Tx, org uuid.UUID, w *chain.Walk) error {
	var seq int64
	var hash chain.Digest
	const head = `SELECT seq, hash FROM heads WHERE tenant_id = $1`
	err := tx.QueryRow(ctx, head, org).Scan(&seq, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		seq, hash, err = 0, chain.Genesis, nil
	}
	last, ours := w.Head()
	switch {
	case err != nil:
		return err
	case seq > last:
		return &chain.Break{Seq: last + 1, Why: fmt.Sprintf("it's missing: the head says there are %d", seq)}
	case seq < last || !bytes.Equal(hash, ours):
		return &chain.Break{Seq: last, Why: "the head says another entry is the newest"}
	}
	return nil
}
