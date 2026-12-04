// Package erasure deletes an organization's rows from a service's own
// database, for good: a batch at a time, safe to run twice, and with a
// report of what it removed.
package erasure

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.temporal.io/sdk/activity"

	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// A Plan is what one service does when an organization is erased: every
// table that holds its rows, deleted in this order, children first, and
// every table it keeps on purpose, with the reason. A table that's in
// neither fails the service's tests.
type Plan struct {
	Step   tenancy.Step
	Tables []string          // "table", by its tenant_id, or "table.column"
	Kept   map[string]string // table: why it stays
}

// Batch is how many rows one statement deletes, so no lock is held for long.
const Batch = 1000

// ErrNotSent is an outbox that still holds an event the relay hasn't sent:
// the step is tried again once it has.
var ErrNotSent = errors.New("erasure: the outbox has events that aren't sent yet")

// Delete removes every row of org from the plan's tables, then the events it
// published from the outbox. Each batch is its own transaction, as the
// organization, so the row policy holds the whole time.
func Delete(ctx context.Context, db *pgxpool.Pool, org uuid.UUID, p Plan) (tenancy.Removed, error) {
	r := tenancy.Removed{Step: p.Step.Name, Rows: map[string]int64{}, Kept: p.Kept}
	for _, t := range p.Tables {
		table, column, ok := strings.Cut(t, ".")
		if !ok {
			column = "tenant_id"
		}
		for {
			n, err := deleteBatch(ctx, db, org, table, column)
			r.Rows[table] += n
			if err != nil {
				return r, fmt.Errorf("erasure: %s: %w", table, err)
			}
			if n < Batch {
				break
			}
			if activity.IsActivity(ctx) {
				activity.RecordHeartbeat(ctx, r.Rows)
			}
		}
	}
	n, err := Outbox(ctx, db, org)
	r.Rows["outbox"] = n
	r.At = time.Now()
	return r, err
}

// deleteBatch deletes up to Batch of org's rows from one table.
func deleteBatch(ctx context.Context, db *pgxpool.Pool, org uuid.UUID, table, column string) (int64, error) {
	var n int64
	err := tenant.InTx(tenant.With(ctx, org), db, func(tx pgx.Tx) error {
		t, c := pgx.Identifier{table}.Sanitize(), pgx.Identifier{column}.Sanitize()
		// A row's place, ctid, is only unique inside one table, and a partitioned
		// table is many: tableoid says which.
		del := fmt.Sprintf("DELETE FROM %s WHERE (tableoid, ctid) IN "+
			"(SELECT tableoid, ctid FROM %s WHERE %s = $1 LIMIT %d)", t, t, c, Batch)
		tag, err := tx.Exec(ctx, del, org)
		n = tag.RowsAffected()
		return err
	})
	return n, err
}

// Outbox deletes the events org's rows published. The service's role can't
// delete from its outbox: erase_outbox is the one narrow way, and it only
// takes events that are sent.
func Outbox(ctx context.Context, db *pgxpool.Pool, org uuid.UUID) (int64, error) {
	var total int64
	for {
		var n int64
		if err := db.QueryRow(ctx, "SELECT erase_outbox($1, $2)", org, Batch).Scan(&n); err != nil {
			return total, err
		}
		total += n
		if n < Batch {
			break
		}
	}
	var left int
	const unsent = "SELECT count(*) FROM outbox WHERE tenant_id = $1"
	if err := db.QueryRow(ctx, unsent, org).Scan(&left); err != nil {
		return total, err
	}
	if left > 0 {
		return total, ErrNotSent
	}
	return total, nil
}
