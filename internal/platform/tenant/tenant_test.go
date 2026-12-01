package tenant

import (
	"errors"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"
)

func TestFrom(t *testing.T) {
	id := uuid.NewV7()
	if got, ok := From(With(t.Context(), id)); !ok || got != id {
		t.Fatalf("got %v, %v, want the tenant we put in", got, ok)
	}
	if _, ok := From(t.Context()); ok {
		t.Fatal("a context nobody touched has a tenant")
	}
	if _, ok := From(With(t.Context(), uuid.Nil())); ok {
		t.Fatal("the nil UUID counts as a tenant")
	}
}

// Without a tenant, InTx gives up before it touches the database. The pool here is nil,
// so if it tried, this test would panic.
func TestInTxFailsClosed(t *testing.T) {
	ran := false
	err := InTx(t.Context(), nil, func(pgx.Tx) error {
		ran = true
		return nil
	})
	if !errors.Is(err, ErrNoTenant) || ran {
		t.Fatalf("got %v, ran: %v, want ErrNoTenant and nothing run", err, ran)
	}
}
