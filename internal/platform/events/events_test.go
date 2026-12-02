package events

import (
	"testing"
	"time"
	"uuid"

	"google.golang.org/protobuf/proto"

	eventsv1 "github.com/dev-marker/pulse/gen/pulse/events/v1"
	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
)

// What goes into an envelope comes out of it.
func TestEnvelope(t *testing.T) {
	payload, _ := proto.Marshal(&identityv1.OrganizationCreated{Name: "Acme Inc"})
	in := Event{
		ID: uuid.NewV7(), Type: OrganizationCreated, Tenant: uuid.NewV7(),
		Time: time.Now().UTC().Truncate(time.Microsecond), Payload: payload,
	}
	data, err := encode(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := decode(data)
	if err != nil {
		t.Fatal(err)
	}
	var created identityv1.OrganizationCreated
	if err := out.Decode(&created); err != nil || created.GetName() != "Acme Inc" {
		t.Fatalf("got %v, %v, want the payload we put in", &created, err)
	}
	if out.ID != in.ID || out.Type != in.Type || out.Tenant != in.Tenant || !out.Time.Equal(in.Time) {
		t.Fatalf("got %+v, want %+v", out, in)
	}
}

// An envelope that doesn't say whose event it is never reaches a handler.
func TestEnvelopeNeedsATenant(t *testing.T) {
	id := uuid.NewV7().String()
	tests := []struct {
		name string
		env  *eventsv1.Envelope
	}{
		{"no tenant", &eventsv1.Envelope{Id: id}},
		{"the nil tenant", &eventsv1.Envelope{Id: id, TenantId: uuid.Nil().String()}},
		{"a tenant that isn't a UUID", &eventsv1.Envelope{Id: id, TenantId: "acme"}},
		{"no event ID", &eventsv1.Envelope{TenantId: id}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, _ := proto.Marshal(tt.env)
			if e, err := decode(data); err == nil {
				t.Fatalf("got %+v, want it refused", e)
			}
		})
	}
	if _, err := decode([]byte("hello")); err == nil {
		t.Fatal("bytes that aren't an envelope were accepted")
	}
}
