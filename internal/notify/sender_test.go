package notify

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	notifyv1 "github.com/dev-marker/pulse/gen/pulse/notify/v1"
	"github.com/dev-marker/pulse/internal/notify/migrations"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/events/natstest"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// mailbox is a Mailer that keeps who it wrote to, and about what, and fails
// while it's told to.
type mailbox struct {
	mu   sync.Mutex
	sent []string
	fail error
}

func (m *mailbox) Send(_ context.Context, to string, msg Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	m.sent = append(m.sent, to+": "+msg.Subject)
	return nil
}

// soon makes everything org has queued due now, as if its time had come.
func soon(t *testing.T, db *pgxpool.Pool, org uuid.UUID) {
	t.Helper()
	err := tenant.InTx(tenant.With(t.Context(), org), db, func(tx pgx.Tx) error {
		const closed = `UPDATE notifications SET open_until = now() - interval '1 second'
			WHERE tenant_id = $1`
		if _, err := tx.Exec(t.Context(), closed, org); err != nil {
			return err
		}
		_, err := tx.Exec(t.Context(), "UPDATE sends SET due_at = now() WHERE tenant_id = $1", org)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// statuses is how each of org's alerts stands, as "who channel status tries".
func statuses(t *testing.T, db *pgxpool.Pool, org uuid.UUID) []string {
	t.Helper()
	var got []string
	err := tenant.InTx(tenant.With(t.Context(), org), db, func(tx pgx.Tx) error {
		const each = `SELECT split_part(address, '@', 1) || ' ' || channel || ' ' || status
				|| ' ' || attempts
			FROM deliveries d JOIN notifications n ON n.id = d.notification_id
			WHERE d.tenant_id = $1 AND n.kind = $2 ORDER BY 1`
		rows, _ := tx.Query(t.Context(), each, org, MonitorDown.Name)
		var err error
		got, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// round has a sender do one round.
func round(t *testing.T, s *Sender) {
	t.Helper()
	if _, err := s.Round(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// While the mail server is away, an email fails, and waits ten seconds, then
// thirty. When it's back, the email goes out, once. The inbox never waited.
func TestSenderRetries(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, _, _ := acme(t, db)
	handle(t, db, "notify-uptime", Uptime, down(t, org, "shop", time.Now().UTC()))
	mail := &mailbox{fail: errors.New("mail: connection refused")}
	s := NewSender(db, mail, discard)
	for _, wait := range retryAfter[:2] {
		soon(t, db, org)
		round(t, s)
		var due time.Time
		const next = "SELECT max(due_at) FROM sends WHERE tenant_id = $1"
		if err := db.QueryRow(t.Context(), next, org).Scan(&due); err != nil {
			t.Fatal(err)
		}
		if left := time.Until(due); left < wait-2*time.Second || left > wait {
			t.Fatalf("the next try is in %v, want %v", left, wait)
		}
	}
	mail.fail = nil
	soon(t, db, org)
	round(t, s)
	round(t, s)
	want := []string{"ada email sent 3", "ada inbox sent 1", "grace email sent 3", "grace inbox sent 1"}
	if got := statuses(t, db, org); !slices.Equal(got, want) || len(mail.sent) != 3 {
		t.Fatalf("got %v and %d emails, want %v, and Ada's welcome too", got, len(mail.sent), want)
	}
}

// A mail server that never comes back: after the last try, the delivery has
// failed for good, it says why, and nobody tries again.
func TestSenderGivesUp(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, _, _ := acme(t, db)
	handle(t, db, "notify-uptime", Uptime, down(t, org, "shop", time.Now().UTC()))
	s := NewSender(db, &mailbox{fail: errors.New("mail: connection refused")}, discard)
	for range len(retryAfter) + 2 {
		soon(t, db, org)
		round(t, s)
	}
	tries := strconv.Itoa(len(retryAfter) + 1)
	want := []string{"ada email failed " + tries, "ada inbox sent 1", "grace email failed " + tries,
		"grace inbox sent 1"}
	if got := statuses(t, db, org); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// as is a call from user, in org, the way the kit leaves it in a handler's context.
func as(ctx context.Context, org, user uuid.UUID) context.Context {
	return authn.With(tenant.With(ctx, org), authn.Claims{Tenant: org, Subject: user.String()})
}

// Grace's stream is held by one copy of notify, and her item is sent by
// another. It reaches her anyway, and her inbox has it, unread, until she
// reads it.
func TestStreamOnAnotherCopy(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, _, grace := acme(t, db)
	one, two := natstest.Connect(t), natstest.Connect(t)
	first, second := NewHub(), NewHub()
	for _, copy := range []struct {
		hub *Hub
		bus *events.Bus
	}{{first, one}, {second, two}} {
		go func() { _ = copy.hub.Run(copy.bus)(t.Context()) }()
	}
	items, stop := second.Subscribe(org, grace)
	defer stop()
	time.Sleep(500 * time.Millisecond) // a watch hears from when it starts

	handle(t, db, "notify-uptime", Uptime, down(t, org, "shop", time.Now().UTC()))
	soon(t, db, org)
	round(t, NewSender(db, &mailbox{}, discard)) // the first copy sends
	// The outbox goes out a batch at a time, and other tests leave rows in it.
	relay := events.NewRelay(db, one, discard)
	for {
		n, err := relay.Drain(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	select {
	case it := <-items:
		if it.GetTitle() != "Acme Inc: shop is down" {
			t.Fatalf("got %q, want the alert", it.GetTitle())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the item never reached the stream on the second copy")
	}

	h, ctx := NewHandler(db, second), as(t.Context(), org, grace)
	inbox, err := h.ListInbox(ctx, &notifyv1.ListInboxRequest{})
	if err != nil || inbox.GetUnread() != 1 || len(inbox.GetItems()) != 1 {
		t.Fatalf("got %v, %v, want one unread item", inbox, err)
	}
	read, err := h.MarkRead(ctx, &notifyv1.MarkReadRequest{Id: inbox.GetItems()[0].GetId()})
	if err != nil || read.GetUnread() != 0 {
		t.Fatalf("got %v, %v, want nothing unread", read, err)
	}
}

// An account email is sent, and then its link is gone from our table. One
// whose link has expired isn't sent at all.
func TestAccountEmailForgetsItsLink(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	h, mail := NewHandler(db, NewHub()), &mailbox{}
	address := uuid.NewV7().String() + "@acme.test"
	_, err := h.SendAccountEmail(t.Context(), &notifyv1.SendAccountEmailRequest{
		Kind: notifyv1.AccountEmail_ACCOUNT_EMAIL_VERIFY, To: address,
		Link:      "http://localhost:8080/v1/verify-email?token=SECRET",
		ExpiresAt: timestamppb.New(time.Now().Add(time.Hour)),
	})
	if err != nil {
		t.Fatal(err)
	}
	const expired = `INSERT INTO account_emails (kind, address, subject, html, body, expires_at)
		VALUES ('reset_password', $1, 'a subject', 'SECRET', 'SECRET', now() - interval '1 minute')`
	if _, err := db.Exec(t.Context(), expired, address); err != nil {
		t.Fatal(err)
	}
	round(t, NewSender(db, mail, discard))

	if !slices.Contains(mail.sent, address+": Confirm your email for Pulse") || len(mail.sent) != 1 {
		t.Fatalf("sent %v, want the verification and nothing else", mail.sent)
	}
	var kept int
	const secrets = `SELECT count(*) FROM account_emails
		WHERE address = $1 AND (html LIKE '%SECRET%' OR body LIKE '%SECRET%' OR status = 'queued')`
	if err := db.QueryRow(t.Context(), secrets, address).Scan(&kept); err != nil || kept != 0 {
		t.Fatalf("%d emails still hold a link, %v", kept, err)
	}
}
