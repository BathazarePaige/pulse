// Package exporttest checks a service's part of a copy against its real
// database: that its plan names every table that holds an organization's
// rows, and that what it writes is that organization's, and nobody else's.
package exporttest

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dev-marker/pulse/internal/platform/erasure/erasuretest"
	"github.com/dev-marker/pulse/internal/platform/export"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
)

// Covers fails for every table that holds an organization's rows that the
// plan neither exports nor leaves out with a reason: a new table that nobody
// added to the plan fails the build.
func Covers(t testing.TB, db *pgxpool.Pool, p export.Plan) {
	t.Helper()
	named := maps.Clone(export.Kit)
	for _, table := range p.Tables {
		named[table.Name] = "exported"
	}
	for table, why := range p.Left {
		if why == "" {
			t.Errorf("%s leaves %s out, and doesn't say why", p.Step.Name, table)
		}
		named[table] = why
	}
	for _, table := range slices.Sorted(maps.Keys(erasuretest.Tables(t, db))) {
		if _, ok := named[table]; !ok {
			t.Errorf("%s has tenant rows that %s neither exports nor leaves out", table, p.Step.Name)
		}
	}
}

// Lines reads back one file as it is, a line at a time.
func Lines(t testing.TB, store files.Store, name string) [][]byte {
	t.Helper()
	rc, _, err := store.Open(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	zr, err := gzip.NewReader(rc)
	if err != nil {
		t.Fatal(err)
	}
	var lines [][]byte
	scan := bufio.NewScanner(zr)
	scan.Buffer(nil, 1<<20)
	for scan.Scan() {
		lines = append(lines, slices.Clone(scan.Bytes()))
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}

// Rows reads back every row in a part's files, as a customer would: each
// file unzipped, a line at a time, by the file's name.
func Rows(t testing.TB, store files.Store, part tenancy.Part) map[string][]map[string]any {
	t.Helper()
	rows := map[string][]map[string]any{}
	for _, f := range part.Files {
		for _, line := range Lines(t, store, f.Name) {
			var row map[string]any
			if err := json.Unmarshal(line, &row); err != nil {
				t.Fatalf("%s: %v", f.Name, err)
			}
			rows[f.Name] = append(rows[f.Name], row)
		}
	}
	return rows
}

// Only fails for a row that isn't org's, and for a column no copy may have.
func Only(t testing.TB, rows map[string][]map[string]any, org uuid.UUID) {
	t.Helper()
	for name, file := range rows {
		for _, row := range file {
			if id, ok := row["tenant_id"]; ok && id != org.String() {
				t.Errorf("%s has a row of %v", name, id)
			}
			for column := range row {
				if export.Never.MatchString(column) {
					t.Errorf("%s has %s", name, column)
				}
			}
		}
	}
	if len(rows) == 0 {
		t.Error("the part is empty")
	}
}
