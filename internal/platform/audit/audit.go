// Package audit is how a service writes down who did what, for its customer's
// audit trail. The audit service keeps the trail.
package audit

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	auditv1 "github.com/dev-marker/pulse/gen/pulse/audit/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/rpc"
)

// The kinds of actor. A member of our staff, working inside a customer's
// account, will be a fourth kind, with their own name and the customer's.
const (
	Person = "person" // somebody signed in to Pulse
	Key    = "key"    // a program, with one of the organization's API keys
	Pulse  = "pulse"  // Pulse itself, in a workflow or a job nobody started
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
	actor, err := actorOf(ctx)
	if err != nil {
		return err
	}
	var diff []*auditv1.Change
	for _, c := range changes {
		if secret(c.Field) {
			return fmt.Errorf("%w: %s", ErrSecret, c.Field)
		}
		diff = append(diff, &auditv1.Change{Field: c.Field, Before: c.Before, After: c.After})
	}
	from := rpc.OriginOf(ctx)
	return events.Add(ctx, tx, subject, &auditv1.Recorded{
		Action:    action,
		Actor:     actor,
		Target:    &auditv1.Party{Kind: t.Kind, Id: t.ID, Name: t.Name},
		Changes:   diff,
		RequestId: rpc.RequestID(ctx),
		Address:   from.Address,
		Client:    from.Client,
	})
}

type actorKey struct{}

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
