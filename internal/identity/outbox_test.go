package identity

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/events/natstest"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// waiting counts the outbox rows of one tenant that no relay has published.
func waiting(t *testing.T, s *PostgresStore, org uuid.UUID) (n int) {
	t.Helper()
	const count = "SELECT count(*) FROM outbox WHERE tenant_id = $1 AND published_at IS NULL"
	if err := s.db.QueryRow(t.Context(), count, org).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// An event exists when its transaction commits, and never when it doesn't.
func TestOutboxIsAtomic(t *testing.T) {
	h, _ := newAuth(t)
	org := newOrg(t, h.store, "Acme Inc")
	ctx := tenant.With(t.Context(), org)
	created := &identityv1.OrganizationCreated{OrganizationId: org.String(), Name: "Acme Inc"}

	boom := errors.New("something after the event went wrong")
	err := tenant.InTx(ctx, h.store.db, func(tx pgx.Tx) error {
		if err := events.Add(ctx, tx, events.OrganizationCreated, created); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) || waiting(t, h.store, org) != 0 {
		t.Fatalf("got %v and %d rows, want a rollback that took the event with it", err, waiting(t, h.store, org))
	}

	err = tenant.InTx(ctx, h.store.db, func(tx pgx.Tx) error {
		return events.Add(ctx, tx, events.OrganizationCreated, created)
	})
	if err != nil || waiting(t, h.store, org) != 1 {
		t.Fatalf("got %v and %d rows, want one event for one commit", err, waiting(t, h.store, org))
	}

	// Outside a tenant's transaction there's nobody to publish for.
	err = pgx.BeginFunc(t.Context(), h.store.db, func(tx pgx.Tx) error {
		return events.Add(t.Context(), tx, events.OrganizationCreated, created)
	})
	if err == nil {
		t.Fatal("an event was added without a tenant")
	}
}

// A sign-up that works leaves its events: the organization, and its owner
// joining it. One that fails leaves none.
func TestSignUpAddsAnEvent(t *testing.T) {
	h, _ := newAuth(t)
	req, session := signUp(t, h, "ada")
	org, _ := uuid.Parse(session.GetOrganizationId())

	var typ string
	var payload []byte
	const row = "SELECT type, payload FROM outbox WHERE tenant_id = $1 AND type = $2"
	err := h.store.db.QueryRow(t.Context(), row, org, events.OrganizationCreated).Scan(&typ, &payload)
	if err != nil {
		t.Fatalf("no event for the new organization: %v", err)
	}
	var created identityv1.OrganizationCreated
	if err := (events.Event{Payload: payload}).Decode(&created); err != nil {
		t.Fatal(err)
	}
	if typ != events.OrganizationCreated || created.GetOwnerEmail() != req.GetEmail() ||
		created.GetOrganizationId() != org.String() || created.GetOwnerUserId() != session.GetUserId() {
		t.Fatalf("got %s %v, want the organization and its owner", typ, &created)
	}

	var before, after int
	const all = "SELECT count(*) FROM outbox"
	_ = h.store.db.QueryRow(t.Context(), all).Scan(&before)
	taken := &identityv1.SignUpRequest{
		Email: "eve-" + uuid.NewV7().String() + "@globex.test", Password: "correct-horse-battery",
		OrganizationName: "Globex", OrganizationSlug: req.GetOrganizationSlug(),
	}
	if _, err := h.SignUp(t.Context(), taken); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("got %v, want already_exists", err)
	}
	_ = h.store.db.QueryRow(t.Context(), all).Scan(&after)
	if after != before {
		t.Fatalf("a sign-up that failed left %d events behind", after-before)
	}
}

// The service can add an event and mark it published. It can't change one, and
// it can't make one disappear.
func TestOutboxCantBeRewritten(t *testing.T) {
	h, _ := newAuth(t)
	for _, query := range []string{
		"UPDATE outbox SET payload = ''",
		"UPDATE outbox SET tenant_id = uuidv7()",
		"DELETE FROM outbox",
	} {
		_, err := h.store.db.Exec(t.Context(), query)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Fatalf("%s: got %v, want permission denied", query, err)
		}
	}
}

// Two relays on one outbox never publish the same row. Stop identity before
// this one: its relay is a third, and it takes rows too.
func TestTwoRelaysShareTheWork(t *testing.T) {
	h, _ := newAuth(t)
	bus := natstest.Connect(t)
	org := newOrg(t, h.store, "Acme Inc")
	ctx := tenant.With(t.Context(), org)

	// Whatever earlier tests left waiting isn't ours to publish.
	const clear = "UPDATE outbox SET published_at = now() WHERE published_at IS NULL"
	if _, err := h.store.db.Exec(ctx, clear); err != nil {
		t.Fatal(err)
	}
	const total = 250
	err := tenant.InTx(ctx, h.store.db, func(tx pgx.Tx) error {
		for range total {
			if err := events.Add(ctx, tx, "pulse.test.relayed", &identityv1.OrganizationCreated{}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	published := make([]int, 2)
	for i := range published {
		relay := events.NewRelay(h.store.db, bus, slog.New(slog.DiscardHandler))
		wg.Go(func() {
			for waiting(t, h.store, org) > 0 {
				n, err := relay.Drain(t.Context())
				if err != nil {
					t.Error(err)
					return
				}
				published[i] += n
			}
		})
	}
	wg.Wait()
	if sum := published[0] + published[1]; sum != total {
		t.Fatalf("two relays published %d + %d rows, want %d between them", published[0], published[1], total)
	}
	if published[0] == 0 || published[1] == 0 {
		t.Logf("one relay did all the work: %v", published)
	}
}

// A committed event wakes a relay that's waiting, long before its next look.
func TestRelayWakesUp(t *testing.T) {
	h, _ := newAuth(t)
	bus := natstest.Connect(t)
	org := newOrg(t, h.store, "Acme Inc")
	ctx, stop := context.WithCancel(tenant.With(t.Context(), org))
	done := make(chan error, 1)
	go func() { done <- events.NewRelay(h.store.db, bus, slog.New(slog.DiscardHandler)).Run(ctx) }()
	defer func() { stop(); <-done }()

	// The relay publishes what it finds, and then it only listens for seconds.
	time.Sleep(time.Second)
	err := tenant.InTx(ctx, h.store.db, func(tx pgx.Tx) error {
		return events.Add(ctx, tx, "pulse.test.woken", &identityv1.OrganizationCreated{})
	})
	if err != nil {
		t.Fatal(err)
	}
	for start := time.Now(); waiting(t, h.store, org) > 0; time.Sleep(20 * time.Millisecond) {
		if time.Since(start) > 2*time.Second {
			t.Fatal("two seconds after the commit, the event still waits: nothing woke the relay")
		}
	}
}
