package identity

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"uuid"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	"github.com/dev-marker/pulse/internal/platform/tenancy"
)

// erasing plays every service's part of an erasure, and writes down the
// order. Services delete their rows at the same time, so the world is shared
// with care.
func (w *world) erasing() *testsuite.TestWorkflowEnvironment {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	var mu sync.Mutex
	try := func(name string) error {
		mu.Lock()
		defer mu.Unlock()
		return w.try(name)
	}
	for _, s := range append(slices.Clone(tenancy.KeyHolders), tenancy.Erasers...) {
		env.RegisterActivityWithOptions(func(context.Context, uuid.UUID) (tenancy.Removed, error) {
			return tenancy.Removed{Step: s.Name, Rows: map[string]int64{"rows": 1}}, try(s.Name)
		}, activity.RegisterOptions{Name: s.Name})
	}
	env.RegisterActivityWithOptions(func(_ context.Context, _ uuid.UUID, report []tenancy.Removed) error {
		mu.Lock()
		defer mu.Unlock()
		w.ran = append(w.ran, tenancy.Erased.Name)
		if len(report) != len(tenancy.KeyHolders)+len(tenancy.Erasers) {
			return errors.New("the report is missing a step")
		}
		return nil
	}, activity.RegisterOptions{Name: tenancy.Erased.Name})
	return env
}

// Keys first, every one of them, then every service's rows, then the
// tombstone with the whole report. A step that fails is tried until it
// works, and nothing after it starts in the meantime.
func TestErasureOrder(t *testing.T) {
	w := &world{flaky: map[string]int{tenancy.DestroyNotifyKeys.Name: 3}}
	env := w.erasing()
	env.ExecuteWorkflow(Erasure, acme.ID)
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	keys := len(tenancy.KeyHolders)
	first := []string{tenancy.DestroyIdentityKeys.Name, tenancy.DestroyNotifyKeys.Name}
	if !slices.Equal(w.ran[:keys], first) {
		t.Fatalf("keys weren't first: %v", w.ran)
	}
	rows := w.ran[keys : len(w.ran)-1]
	for _, s := range tenancy.Erasers {
		if !slices.Contains(rows, s.Name) {
			t.Errorf("%s never ran", s.Name)
		}
	}
	if w.ran[len(w.ran)-1] != tenancy.Erased.Name {
		t.Fatalf("the tombstone wasn't last: %v", w.ran)
	}
}

// The grace period ends: the organization expires, and its erasure is
// written down in the same transaction, once, however often the step runs.
func TestExpiryStartsTheErasure(t *testing.T) {
	h, _ := newAuth(t)
	_, ada := signUp(t, h, "ada")
	org, _ := uuid.Parse(ada.GetOrganizationId())
	const closed = `UPDATE organizations
		SET state = 'closed', state_changed_at = now() - interval '1 minute' WHERE id = $1`
	if _, err := h.store.db.Exec(t.Context(), closed, org); err != nil {
		t.Fatal(err)
	}
	steps := NewSteps(h.store, nil, Links{})
	for range 2 {
		if err := steps.Expire(t.Context(), tenancy.Org{ID: org}); err != nil {
			t.Fatal(err)
		}
	}
	var starts int
	const count = "SELECT count(*) FROM workflow_starts WHERE organization_id = $1 AND workflow = 'erasure'"
	if err := h.store.db.QueryRow(t.Context(), count, org).Scan(&starts); err != nil || starts != 1 {
		t.Fatalf("%d erasures written down, %v, want one", starts, err)
	}
}

// Seal takes a page of organizations, a step in every service that seals
// for each, and continues as a new run from the last one, so no history
// grows long. Only counts go through it.
func TestSealGoesAPageAtATime(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	orgs := make([]uuid.UUID, page+20)
	for i := range orgs {
		orgs[i] = uuid.NewV7()
	}
	env.RegisterActivityWithOptions(func(context.Context) (int, error) { return 3, nil },
		activity.RegisterOptions{Name: tenancy.SealPeople.Name})
	env.RegisterActivityWithOptions(func(_ context.Context, after uuid.UUID, n int) ([]uuid.UUID, error) {
		i := 0
		for i < len(orgs) && orgs[i].Compare(after) <= 0 {
			i++
		}
		return orgs[i:min(i+n, len(orgs))], nil
	}, activity.RegisterOptions{Name: tenancy.Organizations.Name})
	for _, s := range tenancy.Sealers {
		env.RegisterActivityWithOptions(func(context.Context, uuid.UUID) (int, error) { return 1, nil },
			activity.RegisterOptions{Name: s.Name})
	}
	env.ExecuteWorkflow(Seal, tenancy.SealRun{})
	var next *workflow.ContinueAsNewError
	if err := env.GetWorkflowError(); !errors.As(err, &next) {
		t.Fatalf("got %v, want it to continue as a new run", err)
	}
	var run tenancy.SealRun
	if err := converter.GetDefaultDataConverter().FromPayloads(next.Input, &run); err != nil {
		t.Fatal(err)
	}
	if run.After != orgs[page-1] || run.Done != 3+2*page {
		t.Fatalf("continues after %v with %d done", run.After, run.Done)
	}
}
