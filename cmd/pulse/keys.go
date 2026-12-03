package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/crypt"
	"github.com/dev-marker/pulse/internal/platform/postgres"
)

// keys looks after one service's data keys, as the people who run Pulse do,
// with the service's own configuration: its keys database and its keeper.
//
//	pulse keys -service notify roots          what each root key wraps
//	pulse keys -service notify rewrap         wrap every data key with the current root key
//	pulse keys -service notify rotate <org>   give an organization a new data key
//	pulse keys -service notify open <db URL>  try to open every sealed value in a database
func keys(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("keys", flag.ContinueOnError)
	service := flags.String("service", "notify", "the service whose keys these are")
	if err := flags.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*service, "", os.Getenv, config.Keys)
	if err != nil {
		return err
	}
	keeper, err := crypt.NewLocal(cfg.RootKeys)
	if err != nil {
		return err
	}
	db, err := postgres.Open(ctx, cfg.KeysURL, "pulse-keys")
	if err != nil {
		return err
	}
	defer db.Close()
	k := crypt.NewKeys(db, keeper, *service)

	switch flags.Arg(0) {
	case "roots":
		roots, err := k.Roots(ctx)
		if err != nil {
			return err
		}
		for _, id := range slices.Sorted(maps.Keys(roots)) {
			fmt.Printf("%s wraps %d data keys\n", id, roots[id])
		}
		if roots[keeper.Current()] == sum(roots) {
			fmt.Printf("only %s is in use: every other root key can be retired\n", keeper.Current())
		}
		return nil
	case "rewrap":
		start := time.Now()
		n, err := k.Rewrap(ctx)
		if err != nil {
			return err
		}
		took := time.Since(start).Round(time.Microsecond)
		fmt.Printf("rewrapped %d data keys with %s in %s\n", n, keeper.Current(), took)
		return nil
	case "rotate":
		org, err := uuid.Parse(flags.Arg(1))
		if err != nil {
			return fmt.Errorf("rotate: an organization's ID: %w", err)
		}
		version, err := k.Rotate(ctx, org)
		if err != nil {
			return err
		}
		fmt.Printf("%s seals with data key %d from now on\n", org, version)
		return nil
	case "open":
		return openAll(ctx, k, *service, flags.Arg(1))
	}
	return errors.New("usage: pulse keys -service <name> roots | rewrap | rotate <org> | open <database>")
}

// A place is where a service keeps one sealed field: the table, the column,
// and the columns that say whose it is and which row. No tenant column means
// it's sealed with Pulse's own key.
type place struct {
	table, column, tenant, row string
}

// sealed is every sealed field of each service, and how it names an organization.
var sealed = map[string]struct {
	places []place
	name   string
}{
	"notify": {[]place{
		{"webhook_endpoints", "secret", "tenant_id", "id"},
		{"webhook_endpoints", "old_secret", "tenant_id", "id"},
	}, "SELECT name FROM organizations WHERE tenant_id = $1"},
	"identity": {[]place{
		{"sso_connections", "client_secret", "tenant_id", "tenant_id"},
		{"totp_secrets", "secret", "", "user_id"},
	}, "SELECT name FROM organizations WHERE id = $1"},
}

// openAll tries to open every sealed value in a database, a restored backup
// for instance, with the keys we hold today, and counts what opens.
func openAll(ctx context.Context, k *crypt.Keys, service, url string) error {
	fields, ok := sealed[service]
	if !ok {
		return fmt.Errorf("open: %s seals nothing", service)
	}
	db, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer db.Close(ctx)
	for _, p := range fields.places {
		tenant := "'" + crypt.Platform.String() + "'::uuid"
		if p.tenant != "" {
			tenant = p.tenant
		}
		list := fmt.Sprintf("SELECT %s, %s::text, %s_sealed FROM %s WHERE %s_sealed IS NOT NULL ORDER BY 1",
			tenant, p.row, p.column, p.table, p.column)
		rows, _ := db.Query(ctx, list)
		type value struct {
			Tenant uuid.UUID
			Row    string
			Sealed string
		}
		all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[value])
		if err != nil {
			return err
		}
		opened, refused := map[uuid.UUID]int{}, map[uuid.UUID]error{}
		for _, v := range all {
			f := crypt.Field{Tenant: v.Tenant, Table: p.table, Column: p.column, Row: v.Row}
			if _, err := k.Open(ctx, f, v.Sealed); err != nil {
				refused[v.Tenant] = err
				continue
			}
			opened[v.Tenant]++
		}
		for _, v := range all {
			name := "Pulse"
			if v.Tenant != crypt.Platform {
				_ = db.QueryRow(ctx, fields.name, v.Tenant).Scan(&name)
			}
			if err, ok := refused[v.Tenant]; ok {
				fmt.Printf("%-30s %-12s doesn't open: %v\n", p.table+"."+p.column, name, err)
				delete(refused, v.Tenant)
			} else if n, ok := opened[v.Tenant]; ok {
				fmt.Printf("%-30s %-12s %d opened\n", p.table+"."+p.column, name, n)
				delete(opened, v.Tenant)
			}
		}
	}
	return nil
}

func sum(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}
