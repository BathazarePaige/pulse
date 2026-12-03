// Package export writes an organization's copy of its own rows, from a
// service's database into the file store: a table at a time, a page at a
// time, as lines of JSON through gzip, so memory stays flat however big a
// table is.
package export

import (
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.temporal.io/sdk/activity"

	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// A Table is one table in a service's part of the copy.
type Table struct {
	Name string   // the table
	Org  string   // the column that holds the organization: tenant_id when empty
	Key  string   // a uuid column the pages go by; empty for a small table, read whole
	Omit []string // columns that are ours, and not the customer's
}

// A Plan is what one service puts in an organization's copy, and every table
// it leaves out on purpose, with the reason. A table that holds an
// organization's rows and is in neither fails the service's tests.
type Plan struct {
	Step   tenancy.Step
	Tables []Table
	Left   map[string]string
}

// Page is how many rows one query reads, and Part how many go in one file.
// They're variables so a test can make them small.
var (
	Page = 1000
	Part = 100_000
)

// Never are the columns no copy ever has, whatever a plan says: a secret,
// sealed or not, a password, a token, or a hash of one.
var Never = regexp.MustCompile(`secret|password|token|_hash$|_sealed$`)

// Kit is what the kit leaves out of every plan: the outbox is our plumbing.
var Kit = map[string]string{"outbox": "events on their way to our other services"}

// Progress is how far a step got: every file it finished, the table it's
// on, that table's last file, and its last row. The heartbeat carries it, so
// a retry carries on from there instead of starting over.
type Progress struct {
	Files []tenancy.File
	Table int
	Part  int
	After uuid.UUID
}

// Write copies org's rows from every table in the plan into files under dir.
func Write(
	ctx context.Context, db *pgxpool.Pool, store files.Store, dir string, org uuid.UUID, p Plan,
) (tenancy.Part, error) {
	var at Progress
	if activity.IsActivity(ctx) && activity.HasHeartbeatDetails(ctx) {
		if err := activity.GetHeartbeatDetails(ctx, &at); err != nil {
			return tenancy.Part{}, err
		}
		activity.GetLogger(ctx).Info("export: carrying on", "files", len(at.Files), "next", at.Part+1)
	}
	beat := func() {
		if activity.IsActivity(ctx) {
			activity.RecordHeartbeat(ctx, at)
		}
	}
	for ; at.Table < len(p.Tables); at.Table, at.Part, at.After = at.Table+1, 0, uuid.Nil() {
		beat()
		t := p.Tables[at.Table]
		omit, err := omitted(ctx, db, t)
		if err != nil {
			return tenancy.Part{}, err
		}
		for more := true; more; {
			name := fmt.Sprintf("%s/%s.%03d.jsonl.gz", dir, t.Name, at.Part+1)
			last := at.After
			f, err := Lines(ctx, store, name, func(emit func([]byte) error) error {
				var err error
				last, more, err = rows(ctx, db, org, t, omit, last, emit, beat)
				return err
			})
			if err != nil {
				return tenancy.Part{}, fmt.Errorf("export: %s: %w", t.Name, err)
			}
			at.Files, at.Part, at.After = append(at.Files, f), at.Part+1, last
			beat()
		}
	}
	return tenancy.Part{Step: p.Step.Name, Files: at.Files, Left: p.Left}, nil
}

// rows reads up to Part of org's rows after the key after, a page at a time,
// each page in its own short transaction, and emits each row as a line. It
// returns the last key, and whether there may be more.
func rows(
	ctx context.Context, db *pgxpool.Pool, org uuid.UUID, t Table, omit []string, after uuid.UUID,
	emit func([]byte) error, beat func(),
) (uuid.UUID, bool, error) {
	sql := query(t)
	for n := 0; n < Part; n += Page {
		got := 0
		err := tenant.InTx(tenant.With(ctx, org), db, func(tx pgx.Tx) error {
			rs, _ := tx.Query(ctx, sql, org, omit, after)
			var key uuid.UUID
			var line []byte
			_, err := pgx.ForEachRow(rs, []any{&key, &line}, func() error {
				got, after = got+1, key
				return emit(line)
			})
			return err
		})
		if err != nil || got < Page || t.Key == "" {
			return after, false, err
		}
		beat()
	}
	return after, true, nil
}

// query is one page of a table, as a key and the row as JSON, without the
// columns in $2. A small table is read whole.
func query(t Table) string {
	table := pgx.Identifier{t.Name}.Sanitize()
	org := pgx.Identifier{cmp.Or(t.Org, "tenant_id")}.Sanitize()
	if t.Key == "" {
		return fmt.Sprintf("SELECT $3::uuid, to_jsonb(t) - $2::text[] FROM %s t WHERE %s = $1", table, org)
	}
	key := pgx.Identifier{t.Key}.Sanitize()
	return fmt.Sprintf(`SELECT %s, to_jsonb(t) - $2::text[] FROM %s t
		WHERE %s = $1 AND %s > $3 ORDER BY %s LIMIT %d`, key, table, org, key, key, Page)
}

// omitted is the plan's columns to leave out of a table, and every column
// whose name says it's a secret.
func omitted(ctx context.Context, db *pgxpool.Pool, t Table) ([]string, error) {
	const columns = `SELECT column_name FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = $1`
	rs, _ := db.Query(ctx, columns, t.Name)
	names, err := pgx.CollectRows(rs, pgx.RowTo[string])
	omit := append([]string{}, t.Omit...)
	for _, name := range names {
		if Never.MatchString(name) {
			omit = append(omit, name)
		}
	}
	return omit, err
}

// Lines writes one file of the lines fill emits, gzipped, and returns it with
// its rows, its size and the SHA-256 of what was stored.
func Lines(
	ctx context.Context, store files.Store, name string, fill func(emit func([]byte) error) error,
) (tenancy.File, error) {
	f := tenancy.File{Name: name}
	r, w := io.Pipe()
	sum := sha256.New()
	done := make(chan error, 1)
	go func() {
		zw := gzip.NewWriter(io.MultiWriter(w, sum))
		err := fill(func(line []byte) error {
			f.Rows++
			if _, err := zw.Write(line); err != nil {
				return err
			}
			_, err := zw.Write([]byte{'\n'})
			return err
		})
		if err == nil {
			err = zw.Close()
		}
		w.CloseWithError(err)
		done <- err
	}()
	n, err := store.Write(ctx, name, r)
	r.CloseWithError(err)
	if ferr := <-done; err == nil {
		err = ferr
	}
	f.Bytes, f.SHA256 = n, hex.EncodeToString(sum.Sum(nil))
	return f, err
}
