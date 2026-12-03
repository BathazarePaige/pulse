package notify

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
	"github.com/dev-marker/pulse/internal/platform/usage"
)

const (
	batch   = 20               // deliveries a sender claims at a time
	lease   = time.Minute      // a claimed delivery that isn't done by then is due again
	timeout = 10 * time.Second // what one email gets, before it counts as failed
)

// retryAfter is how long a delivery that failed waits for its next try. After
// the last one, it has failed for good: an hour and three quarters of trying.
var retryAfter = []time.Duration{
	10 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute, 30 * time.Minute, time.Hour,
}

// A Sender sends whatever is due. Every copy of notify runs one, and each
// claims its own deliveries, so no delivery is sent by two at once.
type Sender struct {
	db     *pgxpool.Pool
	mailer Mailer
	log    *slog.Logger
}

// NewSender returns a Sender that finds what's due in db, and mails with mailer.
func NewSender(db *pgxpool.Pool, mailer Mailer, log *slog.Logger) *Sender {
	return &Sender{db: db, mailer: mailer, log: log}
}

// Run sends until ctx is done. It looks once a second, and at once again
// after a full batch.
func (s *Sender) Run(ctx context.Context) error {
	for {
		n, err := s.Round(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "sender: round stopped early", "err", err)
		}
		if n == batch {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Second):
		}
	}
}

// due is a delivery a sender has claimed.
type due struct {
	ID     uuid.UUID
	Tenant uuid.UUID
}

// Round claims a batch of what's due, sends it, and returns how many it was.
func (s *Sender) Round(ctx context.Context) (int, error) {
	const claim = `UPDATE sends SET due_at = now() + $2 * interval '1 second'
		WHERE delivery_id IN (
			SELECT delivery_id FROM sends WHERE due_at <= now()
			ORDER BY due_at LIMIT $1 FOR UPDATE SKIP LOCKED
		)
		RETURNING delivery_id, tenant_id`
	rows, _ := s.db.Query(ctx, claim, batch, lease.Seconds())
	claimed, err := pgx.CollectRows(rows, pgx.RowToStructByPos[due])
	if err != nil {
		return 0, err
	}
	for _, d := range claimed {
		if err := s.deliver(tenant.With(ctx, d.Tenant), d.ID); err != nil {
			s.log.WarnContext(ctx, "sender: delivery not done", "delivery", d.ID, "err", err)
		}
	}
	accounts, err := s.accounts(ctx)
	return len(claimed) + accounts, err
}

// delivery is one delivery, and the notification it's of.
type delivery struct {
	ID, User, Notification uuid.UUID
	Channel, Address       string
	Attempts               int
	Kind                   string
	Data                   []byte
	OpenUntil              *time.Time
}

// errStillOpen means a notification is still gathering alerts: its deliveries
// wait for it.
var errStillOpen = errors.New("still gathering alerts")

// deliver sends one delivery. The message is made from the notification as it
// is now, so a group of alerts goes out with every alert that joined it.
func (s *Sender) deliver(ctx context.Context, id uuid.UUID) error {
	var d delivery
	var msg Message
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		const get = `SELECT d.id, d.user_id, d.notification_id, d.channel, d.address, d.attempts,
				n.kind, n.data, n.open_until
			FROM deliveries d JOIN notifications n ON n.id = d.notification_id
			WHERE d.id = $1 AND d.status = 'queued'
			FOR SHARE OF n`
		rows, _ := tx.Query(ctx, get, id)
		var err error
		if d, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[delivery]); err != nil {
			return err
		}
		if d.OpenUntil != nil && d.OpenUntil.After(time.Now()) {
			const later = "UPDATE sends SET due_at = $2 WHERE delivery_id = $1"
			if _, err := tx.Exec(ctx, later, id, *d.OpenUntil); err != nil {
				return err
			}
			return errStillOpen
		}
		kind := kinds[d.Kind]
		data := kind.data()
		if err := json.Unmarshal(d.Data, data); err != nil {
			return err
		}
		if msg, err = render(kind.Name, data); err != nil {
			return err
		}
		if d.Channel == "inbox" {
			return toInbox(ctx, tx, d, msg)
		}
		return nil
	})
	switch {
	case errors.Is(err, errStillOpen) || errors.Is(err, pgx.ErrNoRows):
		return nil // it waits, or somebody else has done it
	case err != nil:
		return err
	case d.Channel == "inbox":
		s.log.InfoContext(ctx, "sender: in the inbox", "delivery", d.ID)
		return nil
	}
	return s.record(ctx, d, s.mail(ctx, d.Address, msg))
}

// mail sends one email, and gives the mail server timeout to take it.
func (s *Sender) mail(ctx context.Context, to string, msg Message) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return s.mailer.Send(ctx, to, msg)
}

// record writes how sending went, and when the next try is due if it failed.
// It runs after the email went out: if notify stops in between, the email is
// sent again. At least once, and never zero times.
func (s *Sender) record(ctx context.Context, d delivery, sent error) error {
	return tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		if sent == nil {
			const done = `UPDATE deliveries SET status = 'sent', attempts = attempts + 1, sent_at = now()
				WHERE id = $1`
			if _, err := tx.Exec(ctx, done, d.ID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "DELETE FROM sends WHERE delivery_id = $1", d.ID); err != nil {
				return err
			}
			s.log.InfoContext(ctx, "sender: sent", "delivery", d.ID)
			return usage.Add(ctx, tx, events.NotifyUsage, usage.Emails, 1)
		}
		tries := d.Attempts + 1
		if tries > len(retryAfter) {
			s.log.ErrorContext(ctx, "sender: failed for good", "delivery", d.ID, "tries", tries, "err", sent)
			const failed = `UPDATE deliveries SET status = 'failed', attempts = $2, error = $3 WHERE id = $1`
			if _, err := tx.Exec(ctx, failed, d.ID, tries, sent.Error()); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "DELETE FROM sends WHERE delivery_id = $1", d.ID)
			return err
		}
		wait := retryAfter[tries-1]
		s.log.WarnContext(ctx, "sender: failed, will try again", "delivery", d.ID, "in", wait.String(),
			"err", sent)
		const again = "UPDATE deliveries SET attempts = $2, error = $3 WHERE id = $1"
		if _, err := tx.Exec(ctx, again, d.ID, tries, sent.Error()); err != nil {
			return err
		}
		const later = "UPDATE sends SET due_at = now() + $2 * interval '1 second' WHERE delivery_id = $1"
		_, err := tx.Exec(ctx, later, d.ID, wait.Seconds())
		return err
	})
}
