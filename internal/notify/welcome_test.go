package notify

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/notify/migrations"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// sent is a Mailer that keeps who it was asked to write to, and about what,
// and can be told to fail.
type sent struct {
	to, subjects []string
	fail         error
}

func (s *sent) Send(_ context.Context, to, subject, html string) error {
	if s.fail != nil {
		return s.fail
	}
	s.to, s.subjects = append(s.to, to), append(s.subjects, subject)
	return nil
}

// created returns the event of a sign-up nobody else has seen.
func created(t *testing.T) events.Event {
	t.Helper()
	org := uuid.NewV7()
	payload, err := proto.Marshal(&identityv1.OrganizationCreated{
		OrganizationId: org.String(), Name: "Acme Inc", OwnerEmail: "ada@acme.test",
	})
	if err != nil {
		t.Fatal(err)
	}
	return events.Event{
		ID: uuid.NewV7(), Type: events.OrganizationCreated, Tenant: org,
		Time: time.Now().UTC(), Payload: payload,
	}
}

// The same event twice is one welcome email. And the handler works as the
// tenant in the envelope.
func TestWelcomeOnce(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	mail := &sent{}
	welcome := NewWelcome(mail)
	var worksFor uuid.UUID
	handle := func(ctx context.Context, tx pgx.Tx, e events.Event) error {
		worksFor, _ = tenant.From(ctx)
		return welcome.Handle(ctx, tx, e)
	}
	consumer := events.NewConsumer(nil, db, "notify-welcome", events.OrganizationCreated, handle,
		slog.New(slog.DiscardHandler))

	e := created(t)
	for _, want := range []bool{true, false, false} {
		fresh, err := consumer.Handle(t.Context(), e)
		if err != nil || fresh != want {
			t.Fatalf("got fresh %v, %v, want %v", fresh, err, want)
		}
	}
	if len(mail.to) != 1 || mail.to[0] != "ada@acme.test" {
		t.Fatalf("sent %v, want one email to Ada", mail.to)
	}
	if worksFor != e.Tenant {
		t.Fatalf("the handler worked for %v, want the tenant in the envelope, %v", worksFor, e.Tenant)
	}
}

// When the email can't be sent, the event isn't recorded. It comes back, and
// the next try sends it.
func TestWelcomeComesBack(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	mail := &sent{fail: errors.New("the mail server is down")}
	consumer := events.NewConsumer(nil, db, "notify-welcome", events.OrganizationCreated,
		NewWelcome(mail).Handle, slog.New(slog.DiscardHandler))

	e := created(t)
	if fresh, err := consumer.Handle(t.Context(), e); err == nil || fresh {
		t.Fatalf("got fresh %v, %v, want the mail server's error", fresh, err)
	}
	mail.fail = nil
	if fresh, err := consumer.Handle(t.Context(), e); err != nil || !fresh {
		t.Fatalf("got fresh %v, %v, want the second try to count as the first", fresh, err)
	}
	if len(mail.to) != 1 {
		t.Fatalf("sent %d emails, want one", len(mail.to))
	}
}
