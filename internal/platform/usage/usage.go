// Package usage is how a service says that a tenant used something we count.
package usage

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	meteringv1 "github.com/dev-marker/pulse/gen/pulse/metering/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// The meters: everything Pulse counts.
const (
	Checks = "checks" // one visit to a monitor's address
	Emails = "emails" // one email to a customer
)

// Meters is every meter, in the order we show them.
var Meters = []string{Checks, Emails}

// Known reports whether meter is one we count.
func Known(meter string) bool {
	return slices.Contains(Meters, meter)
}

// Add writes one usage event into the service's outbox, inside tx, on the
// service's own subject. It's counted if that transaction commits, and never
// if it doesn't.
func Add(ctx context.Context, tx pgx.Tx, subject, meter string, quantity int64) error {
	return events.Add(ctx, tx, subject, &meteringv1.Usage{Meter: meter, Quantity: quantity})
}
