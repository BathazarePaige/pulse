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
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"google.golang.org/protobuf/proto"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/erasure/erasuretest"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/export"
	"github.com/dev-marker/pulse/internal/platform/export/exporttest"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
	"github.com/jackc/pgx/v5"
)

// copier plays every step of a copy's workflow, and writes down what ran,
// when, and the biggest thing any step handed back. Each service "writes" a
// hundred files of a hundred thousand rows: a very big organization.
type copier struct {
	mu      sync.Mutex
	ran     []string
	at      map[string]time.Time
	biggest int
	fail    string // a step that fails for good
}

func (c *copier) env(t *testing.T) *testsuite.TestWorkflowEnvironment {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	c.at = map[string]time.Time{}
	step := func(s tenancy.Step) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.ran = append(c.ran, s.Name)
		c.at[s.Name] = env.Now()
		if s.Name == c.fail {
			return temporal.NewNonRetryableApplicationError("the disk is full", "test", nil)
		}
		return nil
	}
	for _, s := range tenancy.Exporters {
		env.RegisterActivityWithOptions(func(_ context.Context, x tenancy.Export) (tenancy.Part, error) {
			p := tenancy.Part{Step: s.Name, Left: map[string]string{"queue": "ours"}}
			for i := range 100 {
				name := fmt.Sprintf("%s/%s/rows.%03d.jsonl.gz", x.Dir, s.Name, i+1)
				p.Files = append(p.Files, tenancy.File{Name: name, Rows: 100_000, Bytes: 4 << 20,
					SHA256: strings.Repeat("ab", 32)})
			}
			return p, step(s)
		}, activity.RegisterOptions{Name: s.Name})
	}
	plain := func(s tenancy.Step) {
		env.RegisterActivityWithOptions(func(context.Context, tenancy.Export) error { return step(s) },
			activity.RegisterOptions{Name: s.Name})
	}
	plain(tenancy.StartExport)
	plain(tenancy.ExpireExport)
	pack := func(_ context.Context, x tenancy.Export, parts []tenancy.Part) (tenancy.Archive, error) {
		a := tenancy.Archive{File: tenancy.File{Name: x.Dir + ".zip"}, Expires: env.Now().Add(x.Life)}
		return a, step(tenancy.PackExport)
	}
	env.RegisterActivityWithOptions(pack, activity.RegisterOptions{Name: tenancy.PackExport.Name})
	env.RegisterActivityWithOptions(func(context.Context, tenancy.Export, tenancy.Archive) error {
		return step(tenancy.MailExport)
	}, activity.RegisterOptions{Name: tenancy.MailExport.Name})
	env.RegisterActivityWithOptions(func(context.Context, tenancy.Export, string) error {
		return step(tenancy.FailExport)
	}, activity.RegisterOptions{Name: tenancy.FailExport.Name})
	// Every value a step hands back goes into the workflow's history.
	env.SetOnActivityCompletedListener(func(_ *activity.Info, result converter.EncodedValue, _ error) {
		var raw any
		if result == nil || !result.HasValue() || result.Get(&raw) != nil {
			return
		}
		payload, err := converter.GetDefaultDataConverter().ToPayload(raw)
		if err != nil {
			t.Fatal(err)
		}
		c.mu.Lock()
		c.biggest = max(c.biggest, proto.Size(payload))
		c.mu.Unlock()
	})
	return env
}

// A copy of a very big organization: every service writes its part at once,
// then it's packed, mailed, and deleted when its link's life is over. Its
// history only ever holds names and counts.
func TestExportWorkflow(t *testing.T) {
	c := &copier{}
	env := c.env(t)
	x := tenancy.Export{ID: uuid.NewV7(), Org: acme.ID, Dir: "exports/acme/1", Life: 7 * 24 * time.Hour}
	env.ExecuteWorkflow(Export, x)
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	if c.ran[0] != tenancy.StartExport.Name || !slices.Equal(c.ran[len(c.ran)-3:],
		[]string{tenancy.PackExport.Name, tenancy.MailExport.Name, tenancy.ExpireExport.Name}) {
		t.Fatalf("ran %v", c.ran)
	}
	for _, s := range tenancy.Exporters {
		if !slices.Contains(c.ran[1:len(c.ran)-3], s.Name) {
			t.Errorf("%s never ran", s.Name)
		}
	}
	if waited := c.at[tenancy.ExpireExport.Name].Sub(c.at[tenancy.MailExport.Name]); waited < x.Life {
		t.Errorf("the copy was deleted %s after its link went out", waited)
	}
	// A hundred files' names and hashes are about seventeen kilobytes, whatever is in them.
	if c.biggest > 32<<10 {
		t.Errorf("a step handed back %d bytes", c.biggest)
	}
}

// A part that can't be written fails the copy: what was written is deleted,
// and nothing is packed or mailed.
func TestExportFails(t *testing.T) {
	c := &copier{fail: tenancy.ExportMonitor.Name}
	env := c.env(t)
	env.ExecuteWorkflow(Export, tenancy.Export{ID: uuid.NewV7(), Org: acme.ID, Dir: "x", Life: time.Hour})
	if env.GetWorkflowError() == nil {
		t.Fatal("the copy worked without monitor's part")
	}
	if !slices.Contains(c.ran, tenancy.FailExport.Name) || slices.Contains(c.ran, tenancy.PackExport.Name) {
		t.Fatalf("ran %v", c.ran)
	}
}

// One copy at a time, three a day, and only an owner may ask.
func TestOneCopyAtATime(t *testing.T) {
	tm := newTeam(t)
	_, ada := signUp(t, tm.auth, "ada")
	noStarts(t, tm.auth.store, ada)
	h, as := NewExportHandler(tm.auth.store), tm.as(t, ada)
	for i := range 4 {
		res, err := h.RequestExport(as, &identityv1.RequestExportRequest{})
		if i == 3 {
			if connect.CodeOf(err) != connect.CodeResourceExhausted {
				t.Fatalf("a fourth copy in a day: %v", err)
			}
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.RequestExport(as, &identityv1.RequestExportRequest{}); !errors.Is(err, ErrExporting) {
			t.Fatalf("a second copy while one is being made: %v", err)
		}
		ready(t, tm.auth.store, ada, res.GetExport().GetId(), "file")
	}
}

// Opening a copy works only once it's ready, only for its own organization,
// and only until its link's life is over. Each download is in the trail.
func TestOpenExport(t *testing.T) {
	tm := newTeam(t)
	_, ada := signUp(t, tm.auth, "ada")
	_, hedy := signUp(t, tm.auth, "hedy")
	noStarts(t, tm.auth.store, ada)
	h, asAda := NewExportHandler(tm.auth.store), tm.as(t, ada)
	res, err := h.RequestExport(asAda, &identityv1.RequestExportRequest{})
	if err != nil {
		t.Fatal(err)
	}
	id := res.GetExport().GetId()
	open := &identityv1.OpenExportRequest{Id: id}
	if _, err := h.OpenExport(asAda, open); !errors.Is(err, ErrNotReady) {
		t.Fatalf("not ready yet: %v", err)
	}
	ready(t, tm.auth.store, ada, id, "exports/acme/copy.zip")
	before := recorded(t, tm.auth.store, ada.GetOrganizationId())
	got, err := h.OpenExport(asAda, open)
	if err != nil || got.GetFile() != "exports/acme/copy.zip" || !strings.HasSuffix(got.GetName(), ".zip") {
		t.Fatalf("Ada opened %v, %v", got, err)
	}
	if n := recorded(t, tm.auth.store, ada.GetOrganizationId()); n != before+1 {
		t.Errorf("%d audit entries for one download", n-before)
	}
	if _, err := h.OpenExport(tm.as(t, hedy), open); !errors.Is(err, ErrNoExport) {
		t.Fatalf("another organization's owner opened it: %v", err)
	}
	const over = "UPDATE exports SET expires_at = now() - interval '1 second' WHERE id = $1"
	as(t, tm.auth.store, ada, over, id)
	if _, err := h.OpenExport(asAda, open); !errors.Is(err, ErrExpiredCopy) {
		t.Fatalf("after its life: %v", err)
	}
}

// The archive starts with a manifest, and every file in it has the size and
// the hash the manifest says. The parts are gone once it's packed.
func TestPackedHashesMatch(t *testing.T) {
	tm := newTeam(t)
	_, ada := signUp(t, tm.auth, "ada")
	noStarts(t, tm.auth.store, ada)
	h := NewExportHandler(tm.auth.store)
	res, err := h.RequestExport(tm.as(t, ada), &identityv1.RequestExportRequest{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	store, _ := files.NewLocal(dir)
	org, _ := uuid.Parse(ada.GetOrganizationId())
	id, _ := uuid.Parse(res.GetExport().GetId())
	x := tenancy.Export{ID: id, Org: org, Name: "Acme Inc", Dir: "exports/acme/1", Life: time.Hour}
	var parts []tenancy.Part
	for _, service := range []string{"monitor", "notify"} {
		f, err := export.Lines(t.Context(), store, x.Dir+"/"+service+"/rows.001.jsonl.gz",
			func(emit func([]byte) error) error {
				for i := range 500 {
					if err := emit(fmt.Appendf(nil, `{"service": %q, "n": %d}`, service, i)); err != nil {
						return err
					}
				}
				return nil
			})
		if err != nil {
			t.Fatal(err)
		}
		parts = append(parts, tenancy.Part{Step: service + ".Export", Files: []tenancy.File{f}})
	}
	steps := NewSteps(tm.auth.store, store, Links{Base: "http://pulse.test", Key: []byte("k")})
	if err := steps.StartExport(t.Context(), x); err != nil {
		t.Fatal(err)
	}
	a, err := steps.PackExport(t.Context(), x, parts)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(filepath.Join(dir, filepath.FromSlash(a.Name)))
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	if zr.File[0].Name != "manifest.json" {
		t.Fatalf("the first file is %s", zr.File[0].Name)
	}
	var m Manifest
	rc, _ := zr.File[0].Open()
	if err := json.NewDecoder(rc).Decode(&m); err != nil || m.RequestedBy != x.By || len(m.Files) != 2 {
		t.Fatalf("manifest %+v, %v", m, err)
	}
	for i, f := range m.Files {
		rc, _ := zr.File[i+1].Open()
		sum := sha256.New()
		n, _ := io.Copy(sum, rc)
		if zr.File[i+1].Name != f.Name || n != f.Bytes || hex.EncodeToString(sum.Sum(nil)) != f.SHA256 {
			t.Errorf("%s: %d bytes and another hash than the manifest's", f.Name, n)
		}
	}
	if left, _ := store.List(t.Context(), x.Dir+"/"); len(left) != 0 {
		t.Errorf("parts left behind: %v", left)
	}
	if again, err := steps.PackExport(t.Context(), x, parts); err != nil || again.SHA256 != a.SHA256 {
		t.Errorf("packing twice: %v", err)
	}
}

// Identity's part is the organization's, and never a secret: no password,
// no token, no key, sealed or hashed.
func TestEveryTenantTableIsExported(t *testing.T) {
	h, _ := newAuth(t)
	exporttest.Covers(t, h.store.db, exporting)
	org := newOrg(t, h.store, "Acme Inc")
	secrets(t, h, org)
	store, _ := files.NewLocal(t.TempDir())
	part, err := NewSteps(h.store, store, Links{}).Export(t.Context(), tenancy.Export{Org: org, Dir: "x"})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for name, rows := range exporttest.Rows(t, store, part) {
		table := strings.TrimSuffix(filepath.Base(name), ".001.jsonl.gz")
		for _, row := range rows {
			seen[table]++
			for column := range row {
				if export.Never.MatchString(column) {
					t.Errorf("%s has %s", table, column)
				}
			}
		}
	}
	for _, table := range []string{"organizations", "members", "invitations", "api_keys",
		"sso_connections"} {
		if seen[table] == 0 {
			t.Errorf("%s isn't in the copy", table)
		}
	}
}

// secrets gives org a member, an invitation, an API key and single sign-on:
// every kind of secret identity keeps for an organization.
func secrets(t *testing.T, h *AuthHandler, org uuid.UUID) {
	t.Helper()
	_, ada := signUp(t, h, "ada")
	who := "'" + ada.GetUserId() + "'"
	erasuretest.Seed(t, h.store.db, org,
		`INSERT INTO members (tenant_id, user_id, email, role)
			VALUES ($1, `+who+`, 'ada@acme.test', 'owner')`,
		`INSERT INTO invitations (tenant_id, email, role, token_hash, invited_by, expires_at)
			VALUES ($1, 'grace@acme.test', 'member', '\x01', `+who+`, now() + interval '1 day')`,
		`INSERT INTO api_keys (tenant_id, name, prefix, secret_hash, scopes, created_by)
			VALUES ($1, 'deploy', 'pulse_' || left(md5(random()::text), 12), '\x02', '{monitors:read}',
			`+who+`)`,
		`INSERT INTO sso_connections (tenant_id, issuer, client_id, client_secret_sealed, default_role)
			VALUES ($1, 'https://idp.acme.test', 'pulse', 's1:1:c2VhbGVk', 'member')`)
}

// noStarts deletes the workflow starts a test's copies wrote down, when it's
// over: no starter in another test should find them.
func noStarts(t *testing.T, s *PostgresStore, session *identityv1.Session) {
	t.Cleanup(func() {
		const forget = "DELETE FROM workflow_starts WHERE organization_id = $1"
		_, _ = s.db.Exec(context.Background(), forget, session.GetOrganizationId())
	})
}

// ready marks a copy ready, as packing it would.
func ready(t *testing.T, s *PostgresStore, session *identityv1.Session, id, file string) {
	t.Helper()
	const done = `UPDATE exports SET status = 'ready', ready_at = now(),
		expires_at = now() + interval '1 hour', file = $2, bytes = 6, sha256 = 'ab' WHERE id = $1`
	as(t, s, session, done, id, file)
}

// as runs one statement as the session's organization.
func as(t *testing.T, s *PostgresStore, session *identityv1.Session, sql string, args ...any) {
	t.Helper()
	org, _ := uuid.Parse(session.GetOrganizationId())
	err := tenant.InTx(tenant.With(t.Context(), org), s.db, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), sql, args...)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// recorded is how many audit entries an organization's outbox holds.
func recorded(t *testing.T, s *PostgresStore, org string) int {
	t.Helper()
	var n int
	const count = "SELECT count(*) FROM outbox WHERE tenant_id = $1 AND type = $2"
	if err := s.db.QueryRow(t.Context(), count, org, events.IdentityAudit).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
