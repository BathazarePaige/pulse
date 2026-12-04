package audit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"

	auditv1 "github.com/dev-marker/pulse/gen/pulse/audit/v1"
	"github.com/dev-marker/pulse/internal/audit/chain"
	"github.com/dev-marker/pulse/internal/audit/migrations"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/postgres"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	return NewStore(pgtest.Open(t, "audit", migrations.FS), NewSigner(authn.NewKey()))
}

// as opens a pool to audit's database as one of its roles: owner, or pulse,
// which is the server's superuser here, the way the database's owner is.
func as(t *testing.T, role string) *pgxpool.Pool {
	t.Helper()
	user := map[string]string{"owner": "audit_owner:audit_owner", "superuser": "pulse:pulse"}[role]
	db, err := postgres.Open(t.Context(), "postgres://"+user+"@localhost:5432/audit", "audit-test")
	if err != nil {
		t.Skip("no Postgres on localhost:5432, make up starts one")
	}
	t.Cleanup(db.Close)
	return db
}

// event is one service's entry, as it arrives from NATS.
func event(t *testing.T, org uuid.UUID, action, actor string) events.Event {
	t.Helper()
	payload, err := proto.Marshal(&auditv1.Recorded{
		Action: action, Actor: &auditv1.Party{Kind: "person", Id: actor, Name: actor + "@acme.test"},
		Target: &auditv1.Party{Kind: "monitor", Id: "m-" + action, Name: "Checkout"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return events.Event{
		ID: uuid.NewV7(), Type: events.MonitorAudit, Tenant: org, Time: time.Now().UTC(), Payload: payload,
	}
}

// withTrail gives a new organization n entries, and returns a context that works for it.
func withTrail(t *testing.T, s *Store, n int) context.Context {
	t.Helper()
	org := uuid.NewV7()
	ctx := tenant.With(t.Context(), org)
	for i := range n {
		e := event(t, org, fmt.Sprintf("monitor.changed.%d", i+1), "ada")
		if err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error { return s.Handle(ctx, tx, e) }); err != nil {
			t.Fatal(err)
		}
	}
	return ctx
}

// verdict walks the trail of the organization in ctx.
func verdict(t *testing.T, s *Store, ctx context.Context) Verdict {
	t.Helper()
	v, err := s.Verify(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// tamper runs sql on the organization's entries the way the database's owner
// could: as the superuser, with the triggers switched off for the transaction.
func tamper(t *testing.T, ctx context.Context, sql string) {
	t.Helper()
	org, _ := tenant.From(ctx)
	err := pgx.BeginFunc(t.Context(), as(t, "superuser"), func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL session_replication_role = replica"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, strings.ReplaceAll(sql, ":org", "'"+org.String()+"'"))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// An event that comes twice is one entry: the consumer remembers it.
func TestHandledOnce(t *testing.T) {
	s := newStore(t)
	org := uuid.NewV7()
	e := event(t, org, "monitor.deleted", "ada")
	consumer := events.NewConsumer(nil, s.db, "audit-test", events.Audit, s.Handle, discard)
	for range 2 {
		if _, err := consumer.Handle(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	if v := verdict(t, s, tenant.With(t.Context(), org)); !v.Intact || v.Entries != 1 {
		t.Fatalf("got %+v, want one entry", v)
	}
}

// The service's own role may add and read entries, and nothing else. The
// owner of the table may do anything, and the trigger still says no.
func TestEntriesOnlyGrow(t *testing.T) {
	s := newStore(t)
	ctx := withTrail(t, s, 1)
	org, _ := tenant.From(ctx)
	app := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE entries SET action = 'nothing' WHERE tenant_id = $1", org)
		return err
	})
	var pgErr *pgconn.PgError
	if !errors.As(app, &pgErr) || pgErr.Code != "42501" || !strings.Contains(pgErr.Message, "permission") {
		t.Fatalf("the app role: got %v, want permission denied", app)
	}
	owner := as(t, "owner")
	for _, sql := range []string{
		"UPDATE entries SET action = 'nothing' WHERE tenant_id = $1",
		"DELETE FROM entries WHERE tenant_id = $1",
	} {
		err := tenant.InTx(ctx, owner, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, sql, org)
			return err
		})
		if !errors.As(err, &pgErr) || !strings.Contains(pgErr.Message, "never changed or removed") {
			t.Errorf("the owner, %s: got %v, want the trigger to refuse", sql[:6], err)
		}
	}
	if _, err := owner.Exec(ctx, "TRUNCATE entries"); err == nil {
		t.Error("the owner emptied the table")
	}
}

// Entries for one organization that arrive at once join its chain one at a
// time: numbered without a gap, each after the one before.
func TestAppendsTakeTurns(t *testing.T) {
	s := newStore(t)
	org := uuid.NewV7()
	ctx := tenant.With(t.Context(), org)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			e := event(t, org, fmt.Sprintf("monitor.changed.%d", i), "ada")
			err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error { return s.Handle(ctx, tx, e) })
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if v := verdict(t, s, ctx); !v.Intact || v.Entries != 40 {
		t.Fatalf("got %+v, want 40 entries in one unbroken chain", v)
	}
}

// The order of a trail is the order entries reached us. When it happened is
// kept beside it: events from two services don't arrive in order.
func TestOrderOfArrival(t *testing.T) {
	s := newStore(t)
	org := uuid.NewV7()
	ctx := tenant.With(t.Context(), org)
	late, early := event(t, org, "member.removed", "ada"), event(t, org, "monitor.deleted", "ada")
	early.Time = late.Time.Add(-time.Minute)
	for _, e := range []events.Event{late, early} {
		if err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error { return s.Handle(ctx, tx, e) }); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Entries(ctx, Filter{}, 0, 10, func(pgx.Tx) error { return nil })
	if err != nil || len(got) != 2 {
		t.Fatalf("got %v, %v", got, err)
	}
	newest, first := got[0], got[1]
	inOrder := first.Action == "member.removed" && newest.Action == "monitor.deleted"
	if !inOrder || !newest.Time.Before(first.Time) {
		t.Fatalf("got %+v, want arrival order with the earlier time second", got)
	}
	if v := verdict(t, s, ctx); !v.Intact {
		t.Fatalf("got %+v", v)
	}
}

// Whoever owns the database can change an entry, take one out, or slip one
// in. Each time the walk names the first entry that isn't true any more.
func TestTamperingIsFound(t *testing.T) {
	s := newStore(t)
	for _, tt := range []struct {
		name, sql string
		seq       int64
		why       string
	}{
		{"changed", `UPDATE entries SET body = convert_to(replace(convert_from(body, 'UTF8'),
			'ada@', 'grace@'), 'UTF8') WHERE tenant_id = :org AND seq = 4`, 4, "isn't what was written"},
		{"removed", `DELETE FROM entries WHERE tenant_id = :org AND seq = 4`, 4, "missing"},
		{"inserted", `UPDATE entries SET seq = seq + 1000000 WHERE tenant_id = :org AND seq >= 4;
			UPDATE entries SET seq = seq - 999999 WHERE tenant_id = :org AND seq > 1000000;
			INSERT INTO entries (id, tenant_id, seq, occurred_at, action, actor_id, actor_name,
				target_id, body, prev_hash, hash)
			SELECT uuidv7(), tenant_id, 4, occurred_at, action, actor_id, actor_name, target_id,
				convert_to('{"seq":4,"action":"member.removed"}', 'UTF8'), hash,
				sha256(hash || convert_to('{"seq":4,"action":"member.removed"}', 'UTF8'))
			FROM entries WHERE tenant_id = :org AND seq = 3`, 5, "doesn't follow"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := withTrail(t, s, 6)
			tamper(t, ctx, tt.sql)
			v := verdict(t, s, ctx)
			if v.Intact || v.BrokenAt != tt.seq || !strings.Contains(v.Problem, tt.why) {
				t.Fatalf("got %+v, want entry %d: %s", v, tt.seq, tt.why)
			}
		})
	}
}

// rewrite changes entry 3 and works out every hash after it again, and the
// head too: what someone who knows how the chain works would do.
const rewrite = `UPDATE entries SET body = convert_to(replace(convert_from(body, 'UTF8'),
		'ada@', 'grace@'), 'UTF8') WHERE tenant_id = :org AND seq = 3;
	DO $$
	DECLARE r record; prev bytea;
	BEGIN
		SELECT hash INTO prev FROM entries WHERE tenant_id = :org AND seq = 2;
		FOR r IN SELECT seq, body FROM entries WHERE tenant_id = :org AND seq >= 3 ORDER BY seq LOOP
			UPDATE entries SET prev_hash = prev, hash = sha256(prev || r.body)
				WHERE tenant_id = :org AND seq = r.seq RETURNING hash INTO prev;
		END LOOP;
		UPDATE heads SET hash = prev WHERE tenant_id = :org;
	END $$;`

// A full rewrite fools the bare chain, and the signed checkpoint catches it.
func TestCheckpointCatchesARewrite(t *testing.T) {
	s := newStore(t)
	ctx := withTrail(t, s, 6)
	if signed, err := s.Checkpoint(ctx); err != nil || !signed {
		t.Fatalf("got %v, %v, want a checkpoint", signed, err)
	}
	if signed, err := s.Checkpoint(ctx); err != nil || signed {
		t.Fatalf("nothing new: got %v, %v, want no second checkpoint", signed, err)
	}
	if v := verdict(t, s, ctx); !v.Intact || v.Checkpoints != 1 {
		t.Fatalf("before: got %+v", v)
	}
	tamper(t, ctx, rewrite)
	v := verdict(t, s, ctx)
	if v.Intact || v.BrokenAt != 6 || !strings.Contains(v.Problem, "checkpoint") {
		t.Fatalf("got %+v, want the checkpoint at entry 6 to disagree", v)
	}
	// And we never sign a chain that doesn't grow out of the one we signed before.
	e := event(t, tenantOf(ctx), "monitor.created", "ada")
	if err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error { return s.Handle(ctx, tx, e) }); err != nil {
		t.Fatal(err)
	}
	var broken *chain.Break
	if _, err := s.Checkpoint(ctx); !errors.As(err, &broken) || broken.Seq != 7 {
		t.Fatalf("got %v, want a refusal to sign a rewritten trail", err)
	}
}

func tenantOf(ctx context.Context) uuid.UUID {
	org, _ := tenant.From(ctx)
	return org
}

var discard = slog.New(slog.DiscardHandler)

// A checkpoint whose signature doesn't check out is a broken trail, said
// plainly, and not a panic that takes the service down with it.
func TestForgedSignatureIsABreak(t *testing.T) {
	s := newStore(t)
	ctx := withTrail(t, s, 3)
	if signed, err := s.Checkpoint(ctx); err != nil || !signed {
		t.Fatalf("got %v, %v, want a checkpoint", signed, err)
	}
	tamper(t, ctx, "UPDATE checkpoints SET signature = sha512(signature) WHERE tenant_id = :org")
	v := verdict(t, s, ctx)
	if v.Intact || v.BrokenAt != 3 || !strings.Contains(v.Problem, "signature") {
		t.Fatalf("got %+v, want the signature at entry 3 refused", v)
	}
}
