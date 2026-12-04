package events

import (
	"errors"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

// NATS lets nobody in without a user, and a service publishes only its own
// events: notify can't say that an invoice was paid. Without the Compose NATS
// the test is skipped.
func TestNATSIsLocked(t *testing.T) {
	_, err := nats.Connect("nats://localhost:4222", nats.Timeout(time.Second))
	switch {
	case errors.Is(err, nats.ErrNoServers):
		t.Skip("no NATS on localhost:4222, make up starts one")
	case !errors.Is(err, nats.ErrAuthorization):
		t.Fatalf("a stranger connected: %v", err)
	}

	refused := make(chan error, 1)
	nc, err := nats.Connect("nats://notify:notify@localhost:4222",
		nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, err error) { refused <- err }))
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	if err := nc.Publish(InvoicePaid, []byte("forged")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-refused:
		if !errors.Is(err, nats.ErrPermissionViolation) {
			t.Fatalf("got %v, want a permissions violation", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("notify published billing's event, and NATS took it")
	}
}
