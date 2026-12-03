package notify

import (
	"context"
	"fmt"
	"html"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	meteringv1 "github.com/dev-marker/pulse/gen/pulse/metering/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/usage"
)

// Billing tells an organization's billing contact how its payments are going.
type Billing struct {
	mailer Mailer
}

// NewBilling returns the handler for billing's dunning and account events.
func NewBilling(mailer Mailer) *Billing {
	return &Billing{mailer: mailer}
}

// Handle sends one email for one event. It reads who to write to from our own
// copy, in the same transaction, so it never calls identity.
func (b *Billing) Handle(ctx context.Context, tx pgx.Tx, e events.Event) error {
	var org, to string
	const contact = "SELECT organization, email FROM contacts WHERE tenant_id = $1"
	if err := tx.QueryRow(ctx, contact, e.Tenant).Scan(&org, &to); err != nil {
		return fmt.Errorf("no contact yet: %w", err)
	}
	var subject, body string
	switch e.Type {
	case events.AttemptFailed:
		var failed billingv1.AttemptFailed
		if err := e.Decode(&failed); err != nil {
			return err
		}
		subject, body = failedEmail(org, &failed)
	case events.AccountSuspended:
		subject, body = suspendedEmail(org)
	case events.AccountRestored:
		subject, body = restoredEmail(org)
	case events.QuotaReached:
		var reached meteringv1.QuotaReached
		if err := e.Decode(&reached); err != nil {
			return err
		}
		subject, body = quotaEmail(org, &reached)
	default:
		return nil // nothing to say about it
	}
	if err := b.mailer.Send(ctx, to, subject, body); err != nil {
		return err
	}
	return usage.Add(ctx, tx, events.NotifyUsage, usage.Emails, 1)
}

// page is a plain email: a heading, and a few paragraphs.
func page(heading string, paragraphs ...string) string {
	body := `<div style="font: 16px/1.5 system-ui, sans-serif; margin: 40px; max-width: 560px">
<h2>` + html.EscapeString(heading) + "</h2>\n"
	for _, p := range paragraphs {
		body += "<p>" + html.EscapeString(p) + "</p>\n"
	}
	return body + "</div>\n"
}

// when is a moment as a person reads it.
func when(t *timestamppb.Timestamp) string {
	return t.AsTime().Format("Monday 2 January at 15:04 MST")
}

// Where to go, and no link: the customer logs in the way they always do.
const howToPay = "To pay another way, log in to Pulse, and add a card under Billing. We'll try it at once."

// failedEmail is the message for a try at an invoice that failed.
func failedEmail(org string, f *billingv1.AttemptFailed) (subject, body string) {
	invoice := fmt.Sprintf("invoice %d", f.GetInvoiceNumber())
	switch {
	case f.GetNextAttemptAt() != nil:
		return "We couldn't take your payment for " + org, page("Your payment didn't go through",
			"We tried to charge your card for "+invoice+", and it didn't go through. That happens, "+
				"usually because a card has expired, or the bank was being careful.",
			"We'll try again on "+when(f.GetNextAttemptAt())+". If the card is fine now, "+
				"you don't need to do anything.",
			howToPay,
			"Nothing changes in the meantime. Your monitors keep running.")
	case f.GetSuspendAt() != nil:
		return "Final notice: " + org + " will be suspended", page("We've stopped trying",
			fmt.Sprintf("We've tried %d times to collect %s, and it didn't go through.",
				f.GetAttempt(), invoice),
			"If it isn't paid by "+when(f.GetSuspendAt())+", we'll suspend "+org+
				". Your monitors will stop being checked, and only billing will stay open.",
			howToPay,
			"Nothing will be deleted, and paying brings everything back at once.")
	}
	return "We still couldn't take your payment for " + org, page("Your payment didn't go through",
		"We tried again to collect "+invoice+", and it didn't go through. "+org+
			" stays suspended until it's paid.",
		howToPay)
}

// suspendedEmail is the message for an organization we've suspended.
func suspendedEmail(org string) (subject, body string) {
	return org + " is suspended", page(org+" is suspended",
		"We still haven't been able to collect your last invoice, so we've suspended "+org+
			". Your monitors aren't being checked right now.",
		"Nothing has been deleted. "+howToPay,
		"Everything comes back the moment the payment goes through.")
}

// restoredEmail is the message for an organization that has paid what it owed.
func restoredEmail(org string) (subject, body string) {
	return "Thank you, " + org + " is all paid up", page("Thank you",
		"Your payment went through, and "+org+" is in good standing again.",
		"Everything works as it should, and every monitor is being checked.")
}
