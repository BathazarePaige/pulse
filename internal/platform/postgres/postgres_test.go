package postgres

import "testing"

// TestOpen needs the Postgres from docker-compose.yml. Without it, it skips and says why.
func TestOpen(t *testing.T) {
	pool, err := Open(t.Context(), "postgres://pulse:pulse@localhost:5432/identity", "test")
	if err != nil {
		t.Skip("no Postgres on localhost:5432, make up starts one")
	}
	defer pool.Close()

	var db, tz, app string
	q := "SELECT current_database(), current_setting('TimeZone'), current_setting('application_name')"
	if err := pool.QueryRow(t.Context(), q).Scan(&db, &tz, &app); err != nil {
		t.Fatal(err)
	}
	if db != "identity" || tz != "UTC" || app != "test" {
		t.Fatalf("got database %q, time zone %q, application %q", db, tz, app)
	}
}
