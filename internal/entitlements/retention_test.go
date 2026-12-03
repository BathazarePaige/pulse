package entitlements

import (
	"testing"

	"github.com/dev-marker/pulse/internal/entitlements/migrations"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/retention/retentiontest"
)

// The periods the database enforces are entitlements's policy, and every column a
// rule dates rows by leads an index.
func TestRetentionIsOneList(t *testing.T) {
	db := pgtest.Open(t, "entitlements", migrations.FS)
	retentiontest.Matches(t, db, Retention)
	retentiontest.Indexed(t, db, Retention)
}
