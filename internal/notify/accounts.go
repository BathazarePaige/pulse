package notify

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	notifyv1 "github.com/dev-marker/pulse/gen/pulse/notify/v1"
)

// SendAccountEmail queues an email with a secret link in it, for identity.
// It's made from its template now, so a bad request fails here, while
// identity is still waiting for the answer. The link is kept until the email
// is sent, or until it expires.
func (h *Handler) SendAccountEmail(
	ctx context.Context, req *notifyv1.SendAccountEmailRequest,
) (*notifyv1.SendAccountEmailResponse, error) {
	to, err := mail.ParseAddress(req.GetTo())
	expires := req.GetExpiresAt().AsTime()
	switch {
	case err != nil || to.Name != "":
		return nil, invalid("to must be an address like ada@example.com")
	case !strings.HasPrefix(req.GetLink(), "http://") && !strings.HasPrefix(req.GetLink(), "https://"):
		return nil, invalid("link must be an http or https address")
	case !expires.After(time.Now()):
		return nil, invalid("expires_at must be in the future")
	}
	link := Link{Link: req.GetLink(), Expires: expires}
	var name string
	var data any
	switch req.GetKind() {
	case notifyv1.AccountEmail_ACCOUNT_EMAIL_VERIFY:
		name, data = "verify_email", link
	case notifyv1.AccountEmail_ACCOUNT_EMAIL_RESET:
		name, data = "reset_password", link
	case notifyv1.AccountEmail_ACCOUNT_EMAIL_INVITE:
		name = "invitation"
		data = Invite{Org: req.GetOrganization(), By: req.GetInvitedBy(), Link: link.Link, Expires: expires}
	default:
		return nil, invalid("kind must say which email")
	}
	msg, err := render(name, data)
	if err != nil {
		return nil, err
	}
	const queue = `INSERT INTO account_emails (kind, address, subject, html, body, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)`
	address := strings.ToLower(to.Address)
	_, err = h.db.Exec(ctx, queue, name, address, msg.Subject, msg.HTML, msg.Text, expires)
	return &notifyv1.SendAccountEmailResponse{}, err
}

// account is an account email a sender has claimed.
type account struct {
	ID                  uuid.UUID
	Address             string
	Subject, HTML, Text string
	Expires             time.Time
	Attempts            int
}

// accounts claims the account emails that are due, and sends them. A link
// that has expired isn't sent at all.
func (s *Sender) accounts(ctx context.Context) (int, error) {
	const claim = `UPDATE account_emails SET due_at = now() + $2 * interval '1 second'
		WHERE id IN (
			SELECT id FROM account_emails WHERE status = 'queued' AND due_at <= now()
			ORDER BY due_at LIMIT $1 FOR UPDATE SKIP LOCKED
		)
		RETURNING id, address, subject, html, body, expires_at, attempts`
	rows, _ := s.db.Query(ctx, claim, batch, lease.Seconds())
	claimed, err := pgx.CollectRows(rows, pgx.RowToStructByPos[account])
	if err != nil {
		return 0, err
	}
	for _, a := range claimed {
		sent := errors.New("the link expired before it could be sent")
		if time.Now().Before(a.Expires) {
			sent = s.mail(ctx, a.Address, Message{Subject: a.Subject, HTML: a.HTML, Text: a.Text})
		}
		if err := s.recordAccount(ctx, a, sent); err != nil {
			return len(claimed), err
		}
	}
	return len(claimed), nil
}

// recordAccount writes how an account email went. Sent, or failed for good,
// its message goes, link and all: nothing secret stays behind.
func (s *Sender) recordAccount(ctx context.Context, a account, sent error) error {
	tries := a.Attempts + 1
	if sent == nil {
		const done = `UPDATE account_emails SET status = 'sent', attempts = $2, sent_at = now(),
			subject = NULL, html = NULL, body = NULL WHERE id = $1`
		_, err := s.db.Exec(ctx, done, a.ID, tries)
		return err
	}
	if tries > len(retryAfter) || !time.Now().Before(a.Expires) {
		s.log.ErrorContext(ctx, "sender: account email failed for good", "email", a.ID, "err", sent)
		const failed = `UPDATE account_emails SET status = 'failed', attempts = $2, error = $3,
			subject = NULL, html = NULL, body = NULL WHERE id = $1`
		_, err := s.db.Exec(ctx, failed, a.ID, tries, sent.Error())
		return err
	}
	wait := retryAfter[tries-1]
	s.log.WarnContext(ctx, "sender: account email failed, will try again", "email", a.ID,
		"in", wait.String(), "err", sent)
	const again = `UPDATE account_emails SET attempts = $2, error = $3,
		due_at = now() + $4 * interval '1 second' WHERE id = $1`
	_, err := s.db.Exec(ctx, again, a.ID, tries, sent.Error(), wait.Seconds())
	return err
}
