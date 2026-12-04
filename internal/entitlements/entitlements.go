// Package entitlements decides what each organization may do: the limits and
// features its plan grants, and an override from staff on top.
package entitlements

import (
	"cmp"
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	entitlementsv1 "github.com/dev-marker/pulse/gen/pulse/entitlements/v1"
	"github.com/dev-marker/pulse/internal/entitlements/db"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Entitlements is what one organization may do right now.
type Entitlements struct {
	Plan     string
	Limits   map[string]int64
	Features map[string]bool
	Until    map[string]time.Time // the keys an override decides, and when each one ends
}

// Proto is the set as the contract and the event carry it.
func (e Entitlements) Proto() *entitlementsv1.Entitlements {
	out := &entitlementsv1.Entitlements{
		Plan: e.Plan, Limits: e.Limits, Features: e.Features,
		Overrides: map[string]*timestamppb.Timestamp{},
	}
	for key, until := range e.Until {
		out.Overrides[key] = timestamppb.New(until)
	}
	return out
}

// Store keeps our copy of who is on what, and the overrides, in our own database.
type Store struct {
	db *pgxpool.Pool
	q  *db.Queries
}

// NewStore returns a store that runs its queries on pool.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{db: pool, q: db.New(pool)}
}

// Resolve returns what the organization in ctx may do right now.
func (s *Store) Resolve(ctx context.Context) (Entitlements, error) {
	var set Entitlements
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) (err error) {
		org, _ := tenant.From(ctx)
		set, err = resolve(ctx, s.q.WithTx(tx), org)
		return err
	})
	return set, err
}

// resolve reads the value of every key for org: its plan's, or its override's.
func resolve(ctx context.Context, q *db.Queries, org uuid.UUID) (Entitlements, error) {
	rows, err := q.Resolve(ctx, org)
	if err != nil {
		return Entitlements{}, err
	}
	set := Entitlements{
		Limits: map[string]int64{}, Features: map[string]bool{}, Until: map[string]time.Time{},
	}
	for _, row := range rows {
		set.Plan = row.PlanID
		if row.Kind == "feature" {
			set.Features[row.Key] = row.Value > 0
		} else {
			set.Limits[row.Key] = row.Value
		}
		if row.ExpiresAt != nil {
			set.Until[row.Key] = *row.ExpiresAt
		}
	}
	return set, nil
}

// Subscribed is the handler for billing's subscription events. It keeps the
// organization's plan and status, and when that's news, tells every service.
func (s *Store) Subscribed(ctx context.Context, tx pgx.Tx, e events.Event) error {
	var sub billingv1.SubscriptionChanged
	if err := e.Decode(&sub); err != nil {
		return err
	}
	q := s.q.WithTx(tx)
	n, err := q.SaveSubscription(ctx, db.SaveSubscriptionParams{
		TenantID: e.Tenant, PlanID: sub.GetPlanId(), Status: sub.GetStatus(), ChangedAt: e.Time,
	})
	if err != nil || n == 0 {
		return err // or older news than what we know
	}
	_, err = announce(ctx, q, tx, e.Tenant)
	return err
}

// announce tells every service what org may do now, through the outbox.
func announce(ctx context.Context, q *db.Queries, tx pgx.Tx, org uuid.UUID) (Entitlements, error) {
	set, err := resolve(ctx, q, org)
	if err != nil {
		return set, err
	}
	return set, events.Add(ctx, tx, events.EntitlementsChanged, set.Proto())
}

// An Override is a value that staff gave one organization for one key.
type Override struct {
	Key       string
	Value     int64
	Reason    string
	GrantedBy string
	Expires   time.Time
}

// ErrNotOverridable is a key that doesn't exist, or one that nobody may override.
var ErrNotOverridable = errors.New("no such key, or not one that we override")

// SetOverride gives the organization in ctx a value of its own for a key, and
// tells every service, in one transaction.
func (s *Store) SetOverride(ctx context.Context, o Override) (Entitlements, error) {
	var set Entitlements
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		q := s.q.WithTx(tx)
		n, err := q.SetOverride(ctx, db.SetOverrideParams{
			TenantID: org, Key: o.Key, Value: o.Value, Reason: o.Reason, GrantedBy: o.GrantedBy,
			ExpiresAt: o.Expires,
		})
		if err != nil || n == 0 {
			return cmp.Or(err, ErrNotOverridable)
		}
		// A value of its own is something we did to the customer: it's in their trail.
		target := audit.Target{Kind: "entitlement", ID: o.Key, Name: o.Key}
		err = audit.Record(ctx, tx, events.EntitlementsAudit, "entitlement.overridden", target,
			audit.Changed("value", "", o.Value), audit.Changed("until", "", o.Expires.Format(time.RFC3339)),
			audit.Changed("reason", "", o.Reason))
		if err != nil {
			return err
		}
		set, err = announce(ctx, q, tx, org)
		return err
	})
	return set, err
}
