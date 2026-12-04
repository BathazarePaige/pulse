// Package audit is how a service writes down who did what, for its customer's
// audit trail. The audit service keeps the trail.
package audit

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	auditv1 "github.com/dev-marker/pulse/gen/pulse/audit/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/rpc"
)

// The kinds of actor.
const (
	Person = "person" // somebody signed in to Pulse
	Key    = "key"    // a program, with one of the organization's API keys
	Pulse  = "pulse"  // Pulse itself, in a workflow or a job nobody started
	Staff  = "staff"  // a member of Pulse's staff, by name, on the customer's behalf
)

// A Target is what an action was done to, named as it was at that moment.
type Target struct {
	Kind string // monitor, member, api_key
	ID   string
	Name string
}

// A Change is one field, before and after.
type Change struct {
	Field, Before, After string
}

// Changed is a change from before to after, written as text.
func Changed(field string, before, after any) Change {
	return Change{Field: field, Before: fmt.Sprint(before), After: fmt.Sprint(after)}
}

var (
	// ErrNoActor is an entry nobody can be named for. We never guess who it was.
	ErrNoActor = errors.New("audit: nobody to name as the actor")
	// ErrSecret is a change whose field looks like a secret: the trail never keeps one.
	ErrSecret = errors.New("audit: that field looks like a secret")
)

// Record writes one entry for the audit trail into the service's outbox,
// inside tx. The entry exists if the change commits, and never if it doesn't.
func Record(ctx context.Context, tx pgx.Tx, subject, action string, t Target, changes ...Change) error {
	msg, err := entry(ctx, action, t, changes)
	if err != nil {
		return err
	}
	return events.Add(ctx, tx, subject, msg)
}

// RecordPlatform writes an entry for Pulse's own trail: a change that belongs
// to no organization, like a flag turned on for everybody. The audit service
// keeps it like any trail, under the nil tenant, and only staff can read it.
func RecordPlatform(
	ctx context.Context, tx pgx.Tx, subject, action string, t Target, changes ...Change,
) error {
	msg, err := entry(ctx, action, t, changes)
	if err != nil {
		return err
	}
	return events.AddPlatform(ctx, tx, subject, msg)
}

// entry is what Record writes: the action, who did it, to what, and how.
func entry(ctx context.Context, action string, t Target, changes []Change) (*auditv1.Recorded, error) {
	actor, err := actorOf(ctx)
	if err != nil {
		return nil, err
	}
	if why, ok := ctx.Value(reasonKey{}).(string); ok && !slices.ContainsFunc(changes, isReason) {
		changes = append(changes, Changed("reason", "", why))
	}
	var diff []*auditv1.Change
	for _, c := range changes {
		if secret(c.Field) {
			return nil, fmt.Errorf("%w: %s", ErrSecret, c.Field)
		}
		diff = append(diff, &auditv1.Change{Field: c.Field, Before: c.Before, After: c.After})
	}
	from := rpc.OriginOf(ctx)
	return &auditv1.Recorded{
		Action:    action,
		Actor:     actor,
		Target:    &auditv1.Party{Kind: t.Kind, Id: t.ID, Name: t.Name},
		Changes:   diff,
		RequestId: rpc.RequestID(ctx),
		Address:   from.Address,
		Client:    from.Client,
	}, nil
}

type (
	actorKey  struct{}
	reasonKey struct{}
)

// Because returns a context whose entries say why. Staff give a reason for
// everything they do to a customer, and it's written beside the change.
func Because(ctx context.Context, why string) context.Context {
	return context.WithValue(ctx, reasonKey{}, why)
}

func isReason(c Change) bool { return c.Field == "reason" }

// AsPulse returns a context in which Pulse itself is the actor: a workflow or
// a job that no request started, named for what it is, like offboarding.
func AsPulse(ctx context.Context, what string) context.Context {
	return context.WithValue(ctx, actorKey{}, &auditv1.Party{Kind: Pulse, Id: what, Name: "Pulse"})
}

// AsPerson returns a context in which a person is the actor, for the call
// that learns who they are before any token says so: signing in.
func AsPerson(ctx context.Context, id uuid.UUID, email string) context.Context {
	return context.WithValue(ctx, actorKey{}, &auditv1.Party{Kind: Person, Id: id.String(), Name: email})
}

// actorOf names whoever is doing what ctx carries out.
func actorOf(ctx context.Context) (*auditv1.Party, error) {
	if who, ok := ctx.Value(actorKey{}).(*auditv1.Party); ok {
		return who, nil
	}
	who, ok := authn.From(ctx)
	switch {
	case ok && who.Staff:
		return &auditv1.Party{Kind: Staff, Id: who.Subject, Name: who.Name}, nil
	case !ok || who.Tenant == uuid.Nil():
		return nil, ErrNoActor
	case who.Key():
		prefix := strings.TrimPrefix(who.Subject, authn.KeySubject)
		return &auditv1.Party{Kind: Key, Id: prefix, Name: who.Name}, nil
	default:
		return &auditv1.Party{Kind: Person, Id: who.Subject, Name: who.Name}, nil
	}
}

// secret reports whether a field's name says it holds something the trail
// must never keep. It's the last net, not the rule: the rule is that nobody
// passes one.
func secret(field string) bool {
	f := strings.ToLower(field)
	for _, word := range []string{"secret", "password", "token", "hash"} {
		if strings.Contains(f, word) {
			return true
		}
	}
	return false
}
