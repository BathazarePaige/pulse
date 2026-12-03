// Package pay is what billing needs from a payment provider, in billing's own
// words, and an adapter for each provider we can use.
package pay

import (
	"context"
	"errors"
	"uuid"

	"github.com/dev-marker/pulse/internal/platform/money"
)

// A Provider holds the money. Billing needs three things from it, and nothing else.
type Provider interface {
	// Customer returns the provider's customer for one of our organizations,
	// and who to write to about money. The first call makes it, and every
	// later call returns the same one. The provider may refuse to make it.
	Customer(ctx context.Context, org uuid.UUID, email string) (string, error)
	// Attach turns a token from the provider's own page into a way to pay for
	// customer, and returns its ID. The card itself never reaches us.
	Attach(ctx context.Context, customer, token string) (string, error)
	// Charge asks for money. The same key always gets the first answer back.
	Charge(ctx context.Context, c Charge) (Payment, error)
}

// ErrRefused is a request the provider said no to, like a token it doesn't know.
var ErrRefused = errors.New("the payment provider refused it")

// A Charge is one request for money.
type Charge struct {
	Customer, Method string
	Amount           money.Money
	Key              string    // the same key is the same charge: we use the invoice's ID
	Tenant, Invoice  uuid.UUID // ours: they come back with every event about it
}

// A Status is how far a payment has got.
type Status string

const (
	Pending   Status = "pending" // the provider will tell us, later
	Succeeded Status = "succeeded"
	Failed    Status = "failed"
)

// A Payment is the provider's answer to a charge.
type Payment struct {
	ID     string
	Status Status
	Reason string // why it failed
}

// An Event is the provider telling us, later, how a payment went.
type Event struct {
	ID              string // the provider's, so we act on each one once
	Payment         Payment
	Amount          money.Money
	Tenant, Invoice uuid.UUID
}
