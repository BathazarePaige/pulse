package audit

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"google.golang.org/protobuf/proto"

	auditv1 "github.com/dev-marker/pulse/gen/pulse/audit/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
)

// Who did it comes from the context, by itself: a person's token, a key's,
// or Pulse at work. A context that names nobody is an error, never a guess.
func TestActor(t *testing.T) {
	ctx, org := t.Context(), uuid.NewV7()
	ada := authn.Claims{Tenant: org, Subject: uuid.NewV7().String(), Name: "ada@acme.test"}
	key := authn.Claims{Tenant: org, Subject: "key:pulse_abcdefghijkl", Name: "deploy script"}
	for _, tt := range []struct {
		name string
		ctx  context.Context
		want *auditv1.Party
	}{
		{"a person", authn.With(ctx, ada), party(Person, ada.Subject, "ada@acme.test")},
		{"an API key", authn.With(ctx, key), party(Key, "pulse_abcdefghijkl", "deploy script")},
		{"Pulse, in a workflow", AsPulse(ctx, "offboarding"), party(Pulse, "offboarding", "Pulse")},
		{"a token for nobody", authn.With(ctx, authn.Claims{Subject: "anonymous"}), nil},
		{"no token at all", ctx, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := actorOf(tt.ctx)
			if tt.want == nil {
				if !errors.Is(err, ErrNoActor) {
					t.Fatalf("got %v, %v, want ErrNoActor", got, err)
				}
				return
			}
			if err != nil || !proto.Equal(got, tt.want) {
				t.Fatalf("got %v, %v, want %v", got, err, tt.want)
			}
		})
	}
}

// A change whose field looks like a secret never reaches an outbox: Record
// refuses it before it writes anything.
func TestNothingSecret(t *testing.T) {
	ctx := AsPulse(t.Context(), "a test")
	for _, field := range []string{"secret", "client_secret", "password_hash", "Token"} {
		err := Record(ctx, nil, "pulse.test.audit.recorded", "x.changed", Target{}, Changed(field, "a", "b"))
		if !errors.Is(err, ErrSecret) {
			t.Errorf("%s: got %v, want ErrSecret", field, err)
		}
	}
}

func party(kind, id, name string) *auditv1.Party {
	return &auditv1.Party{Kind: kind, Id: id, Name: name}
}
