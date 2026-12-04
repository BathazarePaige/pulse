package billing

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/money"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// A Credit is money we owe a customer, and how much of it is left.
type Credit struct {
	ID        uuid.UUID
	Amount    money.Money
	Left      money.Money
	Reason    string
	GrantedBy string
	GrantedAt time.Time
}

// ErrCredit is a credit that isn't money we could owe: nothing, or less.
var ErrCredit = errors.New("a credit is an amount above zero, with a reason")

// Grant gives the tenant a credit, as whoever ctx says, and records it in
// their trail.
func (s *Store) Grant(ctx context.Context, m money.Money, why, by string) (Credit, error) {
	if m.Amount <= 0 || why == "" {
		return Credit{}, ErrCredit
	}
	c := Credit{Amount: m, Left: m, Reason: why, GrantedBy: by}
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		const grant = `INSERT INTO credits (tenant_id, amount, remaining, currency, reason, granted_by)
			VALUES ($1, $2, $2, $3, $4, $5) RETURNING id, granted_at`
		err := tx.QueryRow(ctx, grant, org, m.Amount, m.Currency, why, by).Scan(&c.ID, &c.GrantedAt)
		if err != nil {
			return err
		}
		target := audit.Target{Kind: "credit", ID: c.ID.String(), Name: m.String()}
		return audit.Record(ctx, tx, events.BillingAudit, "credit.granted", target,
			audit.Changed("amount", "", m), audit.Changed("reason", "", why))
	})
	return c, err
}

// Credits returns the tenant's credits that have something left, the oldest first.
func (s *Store) Credits(ctx context.Context) ([]Credit, error) {
	var out []Credit
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) (err error) {
		out, err = credits(ctx, tx)
		return err
	})
	return out, err
}

func credits(ctx context.Context, tx pgx.Tx) ([]Credit, error) {
	const left = `SELECT id, amount, remaining, currency, reason, granted_by, granted_at
		FROM credits WHERE remaining > 0 ORDER BY granted_at FOR UPDATE`
	rows, err := tx.Query(ctx, left)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Credit, error) {
		var c Credit
		var amount, remaining int64
		var currency string
		err := row.Scan(&c.ID, &amount, &remaining, &currency, &c.Reason, &c.GrantedBy, &c.GrantedAt)
		c.Amount = money.New(amount, money.Currency(currency))
		c.Left = money.New(remaining, money.Currency(currency))
		return c, err
	})
}

// applyCredits takes what we owe the customer off a draft invoice's total,
// the oldest credit first, each on a line of its own. A total below zero is
// money we owe them: it becomes a credit for the next invoice, and this one
// comes to zero. It returns the total that's left to pay.
func applyCredits(
	ctx context.Context, tx pgx.Tx, invoice uuid.UUID, total money.Money,
) (money.Money, error) {
	org, _ := tenant.From(ctx)
	const line = `INSERT INTO invoice_lines (tenant_id, invoice_id, description, amount, currency)
		VALUES ($1, $2, $3, $4, $5)`
	if total.Amount < 0 {
		const carry = `INSERT INTO credits (tenant_id, amount, remaining, currency, reason, granted_by)
			VALUES ($1, $2, $2, $3, 'left over from an invoice', 'billing')`
		if _, err := tx.Exec(ctx, carry, org, -total.Amount, total.Currency); err != nil {
			return total, err
		}
		const carried = "Carried to your next invoice"
		_, err := tx.Exec(ctx, line, org, invoice, carried, -total.Amount, total.Currency)
		return money.New(0, total.Currency), err
	}
	left, err := credits(ctx, tx)
	if err != nil {
		return total, err
	}
	for _, c := range left {
		if total.Amount == 0 {
			break
		}
		if c.Left.Currency != total.Currency {
			continue
		}
		use := min(c.Left.Amount, total.Amount)
		const spend = "UPDATE credits SET remaining = remaining - $2 WHERE id = $1"
		if _, err := tx.Exec(ctx, spend, c.ID, use); err != nil {
			return total, err
		}
		_, err := tx.Exec(ctx, line, org, invoice, "Credit: "+c.Reason, -use, total.Currency)
		if err != nil {
			return total, err
		}
		total.Amount -= use
	}
	return total, nil
}
