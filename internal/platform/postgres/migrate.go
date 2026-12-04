package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"

	_ "github.com/jackc/pgx/v5/stdlib" // the "pgx" driver for database/sql, which goose needs
	"github.com/pressly/goose/v3"
)

// Migrate applies the migrations the database at url hasn't seen yet, in order,
// and returns the names of the ones it ran.
func Migrate(ctx context.Context, url string, migrations fs.FS) ([]string, error) {
	db, err := sql.Open("pgx", url)
	if err != nil {
		return nil, fmt.Errorf("database url: %w", err)
	}
	defer db.Close()

	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations)
	if err != nil {
		return nil, err
	}
	results, err := provider.Up(ctx)
	var applied []string
	for _, r := range results {
		if r.Error == nil {
			applied = append(applied, r.Source.Path)
		}
	}
	if err != nil {
		return applied, err
	}
	_, err = db.ExecContext(ctx, ownersOnly)
	return applied, err
}

// ownersOnly takes goose's table back from every role but its owner. The app
// role got it with every other table, by default, and a service that can write
// it can make the next deploy run a migration twice, or skip one.
const ownersOnly = `DO $$
DECLARE r record;
BEGIN
    FOR r IN SELECT DISTINCT grantee FROM information_schema.role_table_grants
        WHERE table_name = 'goose_db_version' AND grantee <> current_user
    LOOP
        EXECUTE format('REVOKE ALL ON goose_db_version FROM %I', r.grantee);
    END LOOP;
END $$`
