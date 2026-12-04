package entitlements

import (
	"context"
	"errors"
	"testing"
	"uuid"

	entitlementsv1 "github.com/dev-marker/pulse/gen/pulse/entitlements/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/postgres"
)

// A change to a flag takes the next version, keeps a record of who changed
// it, from what, to what and why, and tells every service, all in one
// transaction. Only a flag that a migration added can be changed.
// asStaff is ctx with a member of Pulse's staff calling: a flag or an
// override is recorded with whoever changed it.
func asStaff(ctx context.Context) context.Context {
	sam := authn.Claims{Subject: authn.StaffSubject + "sam", Name: "Sam Rivera", Staff: true}
	return authn.With(ctx, sam)
}

func TestSetFlag(t *testing.T) {
	s := newStore(t)
	ctx := asStaff(t.Context())
	key := aFlag(t)
	before := flagOf(t, s, key)
	acme := uuid.NewV7()
	flag, err := s.SetFlag(ctx, FlagChange{
		Key: key, Enabled: true, Percent: 10, AlwaysOn: []uuid.UUID{acme},
		By: "sam@pulse.test", Reason: "ten percent, and Acme",
	})
	if err != nil || flag.GetVersion() <= before.GetVersion() || flag.GetAlwaysOn()[0] != acme.String() {
		t.Fatalf("got %v, %v, want version above %d, on for Acme", flag, err, before.GetVersion())
	}

	var by, reason, from, to string
	const record = `SELECT changed_by, reason, before->>'percent', after->>'percent'
		FROM flag_changes WHERE key = $1 AND version = $2`
	err = s.db.QueryRow(ctx, record, key, flag.GetVersion()).Scan(&by, &reason, &from, &to)
	if err != nil || by != "sam@pulse.test" || reason != "ten percent, and Acme" || to != "10" {
		t.Fatalf("the record says %s, %q, %s to %s (%v)", by, reason, from, to, err)
	}

	var told int
	const news = "SELECT count(*) FROM outbox WHERE type = $1 AND tenant_id = $2"
	if err := s.db.QueryRow(ctx, news, events.FlagChanged, uuid.Nil()).Scan(&told); err != nil || told == 0 {
		t.Fatalf("no event for Pulse itself (%v)", err)
	}

	_, err = s.SetFlag(ctx, FlagChange{Key: "head-check", Reason: "a typo"})
	if !errors.Is(err, ErrNoFlag) {
		t.Fatalf("a flag nobody added: got %v, want ErrNoFlag", err)
	}
}

func flagOf(t *testing.T, s *Store, key string) *entitlementsv1.Flag {
	t.Helper()
	flags, err := s.Flags(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range flags {
		if f.GetKey() == key {
			return f
		}
	}
	t.Fatalf("no flag %s", key)
	return nil
}

// aFlag adds a flag for one test, the way a migration would, as the owner of
// the tables, and takes it out again when the test is over.
func aFlag(t *testing.T) string {
	t.Helper()
	cfg, err := config.Load("entitlements", "", func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	owner, err := postgres.Open(t.Context(), cfg.MigrateURL, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	key := "test-" + uuid.NewV7().String()
	_, err = owner.Exec(t.Context(), `INSERT INTO flags (key, description, owner, remove_by)
		VALUES ($1, 'a flag for one test', 'test', current_date + 1)`, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if owner, err := postgres.Open(context.Background(), cfg.MigrateURL, "test"); err == nil {
			_, _ = owner.Exec(context.Background(), "DELETE FROM flags WHERE key = $1", key)
			owner.Close()
		}
	})
	return key
}
