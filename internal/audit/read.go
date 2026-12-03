package audit

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/audit/chain"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// A Filter is what a security team asks the trail. Empty fields match anything.
type Filter struct {
	Actor    string // a person's ID or address, or a key's prefix
	Action   string // monitor.deleted, or monitor.* for every monitor action
	Target   string // the ID of what it was done to
	From, To time.Time
}

// Entries is a page of the trail of the tenant in ctx, newest first: at most
// n entries that match f, numbered below before (zero for the first page).
// Before they're read, record writes down that they were, in the same
// transaction.
func (s *Store) Entries(
	ctx context.Context, f Filter, before int64, n int, record func(pgx.Tx) error,
) ([]chain.Entry, error) {
	if before == 0 {
		before = 1 << 62
	}
	if f.To.IsZero() {
		f.To = time.Now().Add(time.Hour)
	}
	prefix, wild := strings.CutSuffix(f.Action, "*")
	if !wild {
		prefix = ""
	}
	var entries []chain.Entry
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		if err := record(tx); err != nil {
			return err
		}
		org, _ := tenant.From(ctx)
		const page = `SELECT body FROM entries
			WHERE tenant_id = $1 AND seq < $2
			AND ($3 = '' OR actor_id = $3 OR actor_name = $3)
			AND ($4 = '' OR action = $4 OR ($5 <> '' AND starts_with(action, $5)))
			AND ($6 = '' OR target_id = $6)
			AND occurred_at >= $7 AND occurred_at < $8
			ORDER BY seq DESC LIMIT $9`
		rows, err := tx.Query(ctx, page, org, before, f.Actor, f.Action, prefix, f.Target, f.From, f.To, n)
		if err != nil {
			return err
		}
		entries, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (e chain.Entry, err error) {
			var body []byte
			if err = row.Scan(&body); err == nil {
				err = json.Unmarshal(body, &e)
			}
			return e, err
		})
		return err
	})
	return entries, err
}

// Export sends the trail of the tenant in ctx from from to to, a line at a
// time: each entry as a link, with its hashes and its bytes as they're
// stored, and last, the newest checkpoint among them. A range is whole: it
// runs from the first entry that happened at from or later, to the last one
// before to, and everything between them.
func (s *Store) Export(ctx context.Context, from, to time.Time, send func(line []byte) error) error {
	return tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		var first, last int64
		const bounds = `SELECT coalesce(min(seq) FILTER (WHERE occurred_at >= $2), 0),
				coalesce(max(seq) FILTER (WHERE occurred_at < $3), 0)
			FROM entries WHERE tenant_id = $1`
		if err := tx.QueryRow(ctx, bounds, org, from, to).Scan(&first, &last); err != nil {
			return err
		}
		const links = `SELECT seq, prev_hash, hash, body FROM entries
			WHERE tenant_id = $1 AND seq BETWEEN $2 AND $3 ORDER BY seq`
		rows, err := tx.Query(ctx, links, org, first, last)
		if err != nil {
			return err
		}
		for rows.Next() {
			var l chain.Link
			if err := rows.Scan(&l.Seq, &l.Prev, &l.Hash, &l.Entry); err != nil {
				return err
			}
			line, err := json.Marshal(l)
			if err != nil {
				return err
			}
			if err := send(line); err != nil {
				return err
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		cps, err := checkpoints(ctx, tx, org, first, last)
		if err != nil || len(cps) == 0 {
			return err
		}
		line, err := json.Marshal(map[string]chain.Checkpoint{"checkpoint": cps[len(cps)-1]})
		if err != nil {
			return err
		}
		return send(line)
	})
}
