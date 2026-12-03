package audit

import (
	"context"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/worker"

	"github.com/dev-marker/pulse/internal/platform/erasure"
	"github.com/dev-marker/pulse/internal/platform/export"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Steps is audit's part of a tenant's life: so far, only its end.
type Steps struct {
	store *Store
	files files.Store
}

// NewSteps returns audit's steps, for its worker. Its part of a copy goes into files.
func NewSteps(store *Store, files files.Store) *Steps {
	return &Steps{store: store, files: files}
}

// Register puts audit's steps on its worker, under the names the workflows use.
func (s *Steps) Register(w worker.Registry) {
	tenancy.Register(w, map[tenancy.Step]any{
		tenancy.EraseAudit: s.Erase, tenancy.ExportAudit: s.Export,
	})
}

// exporting is audit's part of a copy: the whole trail, in the format the
// export route already uses, so pulse audit verify checks it offline.
var exporting = export.Plan{
	Step:   tenancy.ExportAudit,
	Tables: []export.Table{{Name: "entries"}}, // through Export, and not page by page
	Left: map[string]string{
		"heads":         "where each trail ends: it's the trail's last line",
		"checkpoints":   "the newest one is the trail's last line",
		"erased_trails": "an erased organization has nothing left to copy",
	},
}

// Export writes the organization's whole trail into one file, in a single
// snapshot: a chain of hashes has to be read whole, or it doesn't verify.
func (s *Steps) Export(ctx context.Context, x tenancy.Export) (tenancy.Part, error) {
	ctx = tenant.With(ctx, x.Org)
	name := x.Dir + "/audit/trail.001.jsonl.gz"
	f, err := export.Lines(ctx, s.files, name, func(emit func([]byte) error) error {
		return s.store.Export(ctx, time.Time{}, time.Now().Add(time.Hour), emit)
	})
	p := tenancy.Part{Step: exporting.Step.Name, Files: []tenancy.File{f}, Left: exporting.Left}
	return p, err
}

// kept is what audit keeps of an erased organization, and why.
var kept = map[string]string{
	"erased_trails": "the record that its trail existed, and how it ended",
}

// Erase takes an organization's trail away. It signs the newest entry
// first, keeps the record that the trail existed, and then removes the
// entries through the one path the table allows.
func (s *Steps) Erase(ctx context.Context, org uuid.UUID) (tenancy.Removed, error) {
	r := tenancy.Removed{Step: tenancy.EraseAudit.Name, Rows: map[string]int64{}, Kept: kept}
	ctx = tenant.With(ctx, org)
	if _, err := s.store.Checkpoint(ctx); err != nil {
		return r, err
	}
	var recorded bool
	err := tenant.InTx(ctx, s.store.db, func(tx pgx.Tx) error {
		const record = `INSERT INTO erased_trails (tenant_id, seq, hash, checkpoint)
			SELECT h.tenant_id, h.seq, h.hash, (
				SELECT to_jsonb(c) - 'id' FROM checkpoints c
				WHERE c.tenant_id = h.tenant_id ORDER BY c.seq DESC LIMIT 1
			)
			FROM heads h WHERE h.tenant_id = $1
			ON CONFLICT (tenant_id) DO NOTHING`
		if _, err := tx.Exec(ctx, record, org); err != nil {
			return err
		}
		const was = "SELECT EXISTS (SELECT 1 FROM erased_trails WHERE tenant_id = $1)"
		return tx.QueryRow(ctx, was, org).Scan(&recorded)
	})
	if err != nil {
		return r, err
	}
	for recorded {
		var n int64
		const erase = "SELECT erase_trail($1, $2)"
		if err := s.store.db.QueryRow(ctx, erase, org, erasure.Batch).Scan(&n); err != nil {
			return r, err
		}
		r.Rows["entries"] += n
		if n < erasure.Batch {
			break
		}
	}
	n, err := erasure.Outbox(ctx, s.store.db, org)
	r.Rows["outbox"], r.At = n, time.Now()
	return r, err
}
