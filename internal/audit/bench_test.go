package audit

import (
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/audit/chain"
	"github.com/dev-marker/pulse/internal/audit/migrations"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// How many entries a second one organization can take, with many appends
// at once: they all wait for the same head row, one at a time.
func BenchmarkAppendOneTenant(b *testing.B) {
	s := NewStore(pgtest.Open(b, "audit", migrations.FS), NewSigner(authn.NewKey()))
	org := uuid.NewV7()
	ctx := tenant.With(b.Context(), org)
	b.SetParallelism(4)
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			e := chain.Entry{ID: uuid.NewV7().String(), Tenant: org.String(), Time: time.Now(),
				Action: "monitor.changed", Actor: chain.Party{Kind: "key", ID: "pulse_loadtest"}}
			err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error { return Append(ctx, tx, org, e) })
			if err != nil {
				b.Error(err)
			}
		}
	})
	b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "entries/s")
}

// How long walking a long trail takes: every hash worked out again.
func BenchmarkVerifyLongTrail(b *testing.B) {
	s := NewStore(pgtest.Open(b, "audit", migrations.FS), NewSigner(authn.NewKey()))
	ctx := tenant.With(b.Context(), uuid.NewV7())
	seed(b, s, ctx, 100_000)
	b.ResetTimer()
	for b.Loop() {
		if v, err := s.Verify(ctx); err != nil || !v.Intact || v.Entries != 100_000 {
			b.Fatalf("got %+v, %v", v, err)
		}
	}
	b.ReportMetric(100_000, "entries")
}

// seed writes n entries for the organization in ctx in one statement, hashed
// the way Append hashes them.
func seed(b *testing.B, s *Store, ctx context.Context, n int) {
	b.Helper()
	org, _ := tenant.From(ctx)
	var ids []string
	var seqs []int64
	var bodies, prevs, hashes [][]byte
	prev := chain.Genesis
	at := time.Now().Add(-time.Hour).UTC()
	for seq := int64(1); seq <= int64(n); seq++ {
		e := chain.Entry{Seq: seq, ID: uuid.NewV7().String(), Tenant: org.String(), Time: at,
			Action: "monitor.changed", Actor: chain.Party{Kind: "key", ID: "pulse_loadtest"}}
		body, _ := chain.Encode(e)
		hash := chain.Hash(prev, body)
		ids, seqs = append(ids, e.ID), append(seqs, seq)
		bodies, prevs, hashes = append(bodies, body), append(prevs, prev), append(hashes, hash)
		prev = hash
	}
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		const many = `INSERT INTO entries (id, tenant_id, seq, occurred_at, action, actor_id,
				actor_name, target_id, body, prev_hash, hash)
			SELECT id, $1, seq, $2, 'monitor.changed', 'pulse_loadtest', '', '', body, prev, hash
			FROM unnest($3::uuid[], $4::bigint[], $5::bytea[], $6::bytea[], $7::bytea[])
				AS t (id, seq, body, prev, hash)`
		if _, err := tx.Exec(ctx, many, org, at, ids, seqs, bodies, prevs, hashes); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO heads (tenant_id, seq, hash) VALUES ($1, $2, $3)", org, n, prev)
		return err
	})
	if err != nil {
		b.Fatal(err)
	}
}
