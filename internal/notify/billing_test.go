package notify

import (
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/internal/notify/migrations"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/tenant/tenanttest"
)

// Acme signs up, and then its payments go badly, and then well. Every event is
// one email to the contact notify kept from the sign-up, however many times
// the event arrives.
func TestBillingEmailsOnce(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	mail := &sent{}
	quiet := slog.New(slog.DiscardHandler)
	billing := NewBilling(mail)
	contacts := events.NewConsumer(nil, db, "notify-contacts", events.OrganizationCreated, SaveContact,
		quiet)
	dunning := events.NewConsumer(nil, db, "notify-dunning", events.AttemptFailed, billing.Handle, quiet)
	accounts := events.NewConsumer(nil, db, "notify-accounts", events.Accounts, billing.Handle, quiet)

	signUp := created(t)
	news := func(subject string, msg proto.Message) events.Event {
		payload, err := proto.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		return events.Event{
			ID: uuid.NewV7(), Type: subject, Tenant: signUp.Tenant, Time: time.Now(), Payload: payload,
		}
	}
	soon := timestamppb.New(time.Now().Add(72 * time.Hour))
	steps := []struct {
		consumer *events.Consumer
		e        events.Event
	}{
		{contacts, signUp},
		{dunning, news(events.AttemptFailed, &billingv1.AttemptFailed{Attempt: 1, NextAttemptAt: soon})},
		{dunning, news(events.AttemptFailed, &billingv1.AttemptFailed{Attempt: 4, SuspendAt: soon})},
		{accounts, news(events.AccountSuspended, &billingv1.SubscriptionChanged{})},
		{accounts, news(events.AccountRestored, &billingv1.SubscriptionChanged{})},
	}
	for _, step := range steps {
		for range 2 {
			if _, err := step.consumer.Handle(t.Context(), step.e); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := []string{"We couldn't take your payment", "Final notice", "is suspended", "all paid up"}
	if len(mail.subjects) != len(want) || slices.ContainsFunc(mail.to, func(to string) bool {
		return to != "ada@acme.test"
	}) {
		t.Fatalf("sent %q to %v, want %d emails to Ada", mail.subjects, mail.to, len(want))
	}
	for i, subject := range mail.subjects {
		if !strings.Contains(subject, want[i]) || !strings.Contains(subject, "Acme Inc") {
			t.Fatalf("email %d is %q, want it about Acme Inc, and %q", i+1, subject, want[i])
		}
	}
}

// Who we write to about a tenant's bills is that tenant's business.
func TestContactsDoNotLeak(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	const insert = `INSERT INTO contacts (tenant_id, organization, email)
		VALUES ($1, 'Acme Inc', 'ada@acme.test') RETURNING id`
	tenanttest.NoLeak(t, db, "contacts", insert, uuid.NewV7(), uuid.NewV7())
}
