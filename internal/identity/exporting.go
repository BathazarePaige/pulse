package identity

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"github.com/dev-marker/pulse/internal/platform/export"
	"github.com/dev-marker/pulse/internal/platform/link"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// copying is how the steps of a copy run: tried again ten times, ten
// minutes a try, and each must say it's alive every two seconds. A step
// that's gone quiet is tried again, from its last heartbeat.
var copying = workflow.ActivityOptions{
	StartToCloseTimeout: 10 * time.Minute,
	HeartbeatTimeout:    2 * time.Second,
	RetryPolicy:         &temporal.RetryPolicy{InitialInterval: time.Second, MaximumAttempts: 10},
}

// Export makes a copy of everything Pulse holds about an organization. Every
// service writes its part into the file store, at the same time, and hands
// back only where its files are. Identity packs them into one archive with a
// manifest, notify sends the link, and a timer deletes the archive when the
// link stops working.
func Export(ctx workflow.Context, x tenancy.Export) error {
	ctx = workflow.WithActivityOptions(ctx, copying)
	if err := do(ctx, tenancy.StartExport, nil, x); err != nil {
		return err
	}
	var writing []workflow.Future
	for _, step := range tenancy.Exporters {
		writing = append(writing, start(ctx, step, x))
	}
	var parts []tenancy.Part
	var failed error
	for _, f := range writing {
		var p tenancy.Part
		if err := f.Get(ctx, &p); err != nil {
			failed = errors.Join(failed, err)
		}
		parts = append(parts, p)
	}
	var archive tenancy.Archive
	if failed == nil {
		failed = do(ctx, tenancy.PackExport, &archive, x, parts)
	}
	if failed != nil {
		return errors.Join(failed, do(ctx, tenancy.FailExport, nil, x, failed.Error()))
	}
	if err := do(ctx, tenancy.MailExport, nil, x, archive); err != nil {
		return err
	}
	if err := workflow.Sleep(ctx, archive.Expires.Sub(workflow.Now(ctx))); err != nil {
		return err
	}
	return do(ctx, tenancy.ExpireExport, nil, x)
}

// exporting is what identity puts in an organization's copy, and what it
// leaves out. Nobody's password, second factor or session is the
// organization's to take.
var exporting = export.Plan{
	Step: tenancy.ExportIdentity,
	Tables: []export.Table{
		{Name: "organizations", Org: "id"},
		{Name: "members", Key: "id"},
		{Name: "roles", Key: "id"},
		{Name: "invitations", Key: "id"},
		{Name: "api_keys", Key: "id"},
		{Name: "sso_connections", Key: "id"},
		{Name: "sso_identities", Key: "id"},
		{Name: "organization_moves", Key: "id"},
		{Name: "holds", Key: "id"},
		{Name: "exports", Key: "id"},
	},
	Left: map[string]string{
		"sessions":         "keys to somebody's account, and nothing more",
		"memberships":      "the same rows as members, kept for each person's own list",
		"api_key_prefixes": "how we find a key by its prefix: the keys are in api_keys",
		"workflow_starts":  "workflows we're about to start: our own plumbing",
		"erasures":         "an erased organization has nothing left to copy",
	},
}

// Export writes identity's part of a copy.
func (s *Steps) Export(ctx context.Context, x tenancy.Export) (tenancy.Part, error) {
	return export.Write(ctx, s.store.db, s.files, x.Dir+"/identity", x.Org, exporting)
}

// StartExport is the first step: the copy is being made.
func (s *Steps) StartExport(ctx context.Context, x tenancy.Export) error {
	return s.store.moveExport(ctx, x, "requested", "running", "")
}

// A Manifest is the first file in every archive: what's in it, who asked,
// and when, every file's rows, size and SHA-256, and what each service left
// out on purpose, and why.
type Manifest struct {
	Format       string                       `json:"format"`
	Organization map[string]string            `json:"organization"`
	RequestedBy  string                       `json:"requested_by"`
	RequestedAt  time.Time                    `json:"requested_at"`
	MadeAt       time.Time                    `json:"made_at"`
	Files        []tenancy.File               `json:"files"`
	Left         map[string]map[string]string `json:"left_out"`
}

// PackExport writes one archive: the manifest first, then every service's
// files as they are. Then the copy is ready, and its parts go.
func (s *Steps) PackExport(
	ctx context.Context, x tenancy.Export, parts []tenancy.Part,
) (tenancy.Archive, error) {
	if a, ok, err := s.store.packed(ctx, x, s.links); ok || err != nil {
		return a, err // packed already: this is a second try
	}
	m := Manifest{
		Format:       "pulse-export/1",
		Organization: map[string]string{"id": x.Org.String(), "name": x.Name},
		RequestedBy:  x.By, RequestedAt: x.At, MadeAt: time.Now().UTC(),
		Left: map[string]map[string]string{},
	}
	for _, p := range parts {
		service, _, _ := strings.Cut(p.Step, ".")
		m.Left[service] = map[string]string{}
		maps.Copy(m.Left[service], p.Left)
		for _, f := range p.Files {
			f.Name = strings.TrimPrefix(f.Name, x.Dir+"/")
			m.Files = append(m.Files, f)
		}
	}
	r, w := io.Pipe()
	sum := sha256.New()
	go func() { w.CloseWithError(s.pack(ctx, io.MultiWriter(w, sum), x, m)) }()
	name := x.Dir + ".zip"
	n, err := s.files.Write(ctx, name, r)
	r.CloseWithError(err)
	if err != nil {
		return tenancy.Archive{}, err
	}
	expires := time.Now().Add(x.Life).Truncate(time.Second)
	a := tenancy.Archive{
		File:    tenancy.File{Name: name, Bytes: n, SHA256: hex.EncodeToString(sum.Sum(nil))},
		Link:    link.URL(s.links.Base, s.links.Key, x.ID, expires),
		Expires: expires,
	}
	set := ", ready_at = now(), expires_at = $4, file = $5, bytes = $6, sha256 = $7"
	err = s.store.moveExport(ctx, x, "running", "ready", set, expires, name, n, a.SHA256)
	if err != nil {
		return a, err
	}
	return a, s.files.Delete(ctx, x.Dir+"/")
}

// pack writes the archive: the manifest, then every file, stored as it is,
// because each one is gzipped already.
func (s *Steps) pack(ctx context.Context, w io.Writer, x tenancy.Export, m Manifest) error {
	zw := zip.NewWriter(w)
	mw, err := zw.Create("manifest.json")
	if err != nil {
		return err
	}
	enc := json.NewEncoder(mw)
	enc.SetIndent("", "  ")
	if err := enc.Encode(m); err != nil {
		return err
	}
	for _, f := range m.Files {
		head := &zip.FileHeader{Name: f.Name, Method: zip.Store, Modified: m.MadeAt}
		fw, err := zw.CreateHeader(head)
		if err != nil {
			return err
		}
		rc, _, err := s.files.Open(ctx, x.Dir+"/"+f.Name)
		if err != nil {
			return fmt.Errorf("pack: %s: %w", f.Name, err)
		}
		_, err = io.Copy(fw, rc)
		rc.Close()
		if err != nil {
			return err
		}
	}
	return zw.Close()
}

// ExpireExport is the end of a copy's life: its link stopped working, so the
// archive goes, and the row says so.
func (s *Steps) ExpireExport(ctx context.Context, x tenancy.Export) error {
	if err := s.files.Delete(ctx, x.Dir+".zip"); err != nil {
		return err
	}
	return s.store.moveExport(ctx, x, "ready", "expired", "")
}

// FailExport marks a copy that couldn't be made, and deletes what it wrote.
func (s *Steps) FailExport(ctx context.Context, x tenancy.Export, why string) error {
	if err := s.files.Delete(ctx, x.Dir+"/"); err != nil {
		return err
	}
	return s.store.moveExport(ctx, x, "running", "failed", ", error = $4", why)
}

// Links is how identity makes the link to a copy: where the gateway is, and
// the key that signs.
type Links struct {
	Base string
	Key  []byte
}

// packed is the archive of a copy that's ready already.
func (s *PostgresStore) packed(
	ctx context.Context, x tenancy.Export, l Links,
) (tenancy.Archive, bool, error) {
	var row exportRow
	err := tenant.InTx(tenant.With(ctx, x.Org), s.db, func(tx pgx.Tx) error {
		var err error
		row, err = oneExport(ctx, tx, x.ID.String())
		return err
	})
	if err != nil || row.Status != "ready" {
		return tenancy.Archive{}, false, err
	}
	return tenancy.Archive{
		File:    tenancy.File{Name: *row.File, Bytes: *row.Bytes, SHA256: *row.SHA256},
		Link:    link.URL(l.Base, l.Key, x.ID, *row.ExpiresAt),
		Expires: *row.ExpiresAt,
	}, true, nil
}

// exportOf is the copy a workflow start is about.
func (s *PostgresStore) exportOf(
	ctx context.Context, org uuid.UUID, life time.Duration,
) (tenancy.Export, error) {
	x, err := s.requested(ctx, org)
	if err != nil {
		return tenancy.Export{}, err
	}
	o, err := s.Org(ctx, org)
	return tenancyExport(x, o.Name, life), err
}
