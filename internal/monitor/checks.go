package monitor

import (
	"cmp"
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/monitor/db"
	"github.com/dev-marker/pulse/internal/monitor/probe"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/paging"
	"github.com/dev-marker/pulse/internal/platform/tenant"
	"github.com/dev-marker/pulse/internal/platform/usage"
)

// A Check is one visit to a monitor's address, as we stored it.
type Check struct {
	ID        uuid.UUID
	MonitorID uuid.UUID
	Skipped   bool // the turn wasn't checked: the Error says why
	probe.Result
}

// Record stores what one visit found, makes it the monitor's status, and adds
// an event when that status changed. It all happens in one transaction: the
// list never says "up" over a check that says "down", and no change goes untold.
//
// due is the turn the check was for, and nil for a check run by hand. A turn
// that has a result already gets no second one: Record returns ErrRecorded.
func (s *Store) Record(
	ctx context.Context, monitorID uuid.UUID, due *time.Time, res probe.Result,
) (Check, error) {
	var check Check
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		q := s.q.WithTx(tx)
		// Two checks of one monitor take turns here, so only one of them can be
		// the one that found it down.
		m, err := q.LockMonitor(ctx, db.LockMonitorParams{TenantID: org, ID: monitorID})
		if err != nil {
			return err
		}
		// A check run by hand is due the moment it starts: the table is
		// partitioned by due_at, so every row needs one.
		turn := cmp.Or(due, &res.StartedAt)
		row, err := q.AddCheckResult(ctx, db.AddCheckResultParams{
			TenantID: org, MonitorID: monitorID, DueAt: *turn, StartedAt: res.StartedAt, Up: res.Up,
			StatusCode: int32(res.StatusCode), Error: res.Error, RemoteAddress: res.RemoteAddr,
			DnsUs: micros(res.DNS), ConnectUs: micros(res.Connect), TlsUs: micros(res.TLS),
			FirstByteUs: micros(res.FirstByte), TotalUs: micros(res.Total), Method: res.Method,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRecorded
		}
		if err != nil {
			return err
		}
		check = checkFromRow(row)
		// One check is one unit of usage, counted with the result it made.
		if err := usage.Add(ctx, tx, events.MonitorUsage, usage.Checks, 1); err != nil {
			return err
		}
		if due != nil {
			// The turn has its result, so it no longer counts as in flight.
			err = q.TurnDone(ctx, db.TurnDoneParams{MonitorID: monitorID, ClaimedTurn: due})
			if err != nil {
				return err
			}
		}
		// A result that arrives late is kept, and changes nothing.
		if m.CheckedAt != nil && !res.StartedAt.After(*m.CheckedAt) {
			return nil
		}
		next := judge(m, res)
		err = q.SetMonitorStatus(ctx, db.SetMonitorStatusParams{
			TenantID: org, ID: monitorID, Status: next.Status, CheckedAt: &res.StartedAt,
			Failures: next.Failures, FailingSince: next.FailingSince,
		})
		if err != nil {
			return err
		}
		return announce(ctx, tx, m, next, res)
	})
	// The monitor was deleted while we were out visiting its address.
	if errors.Is(err, pgx.ErrNoRows) {
		return Check{}, ErrNotFound
	}
	return check, err
}

// Skip records a turn we didn't check, and why. It's in the list of checks,
// and it changes nothing else: not the status, and not the usage.
func (s *Store) Skip(ctx context.Context, monitorID uuid.UUID, due time.Time, why string) error {
	return tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		q := s.q.WithTx(tx)
		turn := db.SkipTurnParams{TenantID: org, MonitorID: monitorID, DueAt: due, Error: why}
		if err := q.SkipTurn(ctx, turn); err != nil {
			return err
		}
		// Skipped is done: the turn no longer counts as in flight.
		return q.TurnDone(ctx, db.TurnDoneParams{MonitorID: monitorID, ClaimedTurn: &due})
	})
}

// A state is what we believe about a monitor after a check.
type state struct {
	Status       string
	Failures     int32      // checks failed in a row
	FailingSince *time.Time // when the first of them started
}

// judge decides what a check means. A check that's up means up, at once. A
// check that failed is counted, and the monitor is down only once as many
// have failed in a row as its owner asked for. Until then it stays as it was.
func judge(m db.Monitor, res probe.Result) state {
	if res.Up {
		return state{Status: StatusUp}
	}
	next := state{Status: m.Status, Failures: m.Failures + 1, FailingSince: m.FailingSince}
	if next.FailingSince == nil {
		next.FailingSince = &res.StartedAt
	}
	if next.Failures >= m.ConfirmAfter {
		next.Status = StatusDown
	}
	return next
}

// announce adds an event when a check changed what we know about a monitor:
// down, once it's sure, and up, when it was down. A first check that finds
// everything fine is no news, and neither is one failure on its own.
func announce(ctx context.Context, tx pgx.Tx, m db.Monitor, next state, res probe.Result) error {
	at := timestamppb.New(res.StartedAt)
	switch {
	case next.Status == StatusDown && m.Status != StatusDown:
		return events.Add(ctx, tx, events.MonitorDown, &monitorv1.MonitorDown{
			MonitorId: m.ID.String(), Name: m.Name, Error: res.Error, CheckedAt: at,
			Since: timestamppb.New(*next.FailingSince),
		})
	case next.Status == StatusUp && m.Status == StatusDown:
		since := res.StartedAt // down since before we counted: nothing better to say
		if m.FailingSince != nil {
			since = *m.FailingSince
		}
		return events.Add(ctx, tx, events.MonitorUp, &monitorv1.MonitorUp{
			MonitorId: m.ID.String(), Name: m.Name, CheckedAt: at, DownSince: timestamppb.New(since),
		})
	}
	return nil
}

// Checks returns a page of a monitor's checks, newest first: at most n of
// them, the ones before the check with the ID last.
func (s *Store) Checks(ctx context.Context, monitorID, last uuid.UUID, n int) ([]Check, error) {
	var checks []Check
	err := s.inTenant(ctx, func(q *db.Queries, org uuid.UUID) error {
		rows, err := q.ListCheckResults(ctx, db.ListCheckResultsParams{
			TenantID: org, MonitorID: monitorID, Before: last, Limit: int32(n),
		})
		for _, row := range rows {
			checks = append(checks, checkFromRow(row))
		}
		return err
	})
	return checks, err
}

func checkFromRow(row db.CheckResult) Check {
	us := func(n int32) time.Duration { return time.Duration(n) * time.Microsecond }
	return Check{ID: row.ID, MonitorID: row.MonitorID, Skipped: row.Skipped, Result: probe.Result{
		StartedAt: row.StartedAt, Method: row.Method, Up: row.Up, StatusCode: int(row.StatusCode),
		Error: row.Error, RemoteAddr: row.RemoteAddress,
		Timings: probe.Timings{
			DNS: us(row.DnsUs), Connect: us(row.ConnectUs), TLS: us(row.TlsUs),
			FirstByte: us(row.FirstByteUs), Total: us(row.TotalUs),
		},
	}}
}

func micros(d time.Duration) int32 {
	return int32(d / time.Microsecond)
}

// RunCheck visits a monitor's address now, stores what it found, and returns it.
func (h *Handler) RunCheck(
	ctx context.Context, req *monitorv1.RunCheckRequest,
) (*monitorv1.RunCheckResponse, error) {
	id, err := uuid.Parse(req.GetMonitorId())
	if err != nil {
		return nil, invalid("monitor_id must be a UUID")
	}
	m, err := h.store.Monitor(ctx, id)
	if err != nil {
		return nil, coded(err)
	}
	// No transaction is open while we wait for somebody else's server.
	res := h.prober.Check(ctx, probe.Target{URL: m.URL, Timeout: m.Timeout, ExpectStatus: m.ExpectedStatus})
	check, err := h.store.Record(ctx, m.ID, nil, res)
	if err != nil {
		return nil, coded(err)
	}
	return &monitorv1.RunCheckResponse{Check: checkToProto(check)}, nil
}

// ListChecks returns a page of a monitor's checks, newest first.
func (h *Handler) ListChecks(
	ctx context.Context, req *monitorv1.ListChecksRequest,
) (*monitorv1.ListChecksResponse, error) {
	id, err := uuid.Parse(req.GetMonitorId())
	if err != nil {
		return nil, invalid("monitor_id must be a UUID")
	}
	size, err := paging.Size(req.GetPageSize())
	if err != nil {
		return nil, invalid(err.Error())
	}
	last, ok, err := paging.Last(req.GetPageToken())
	if err != nil {
		return nil, invalid(err.Error())
	}
	if !ok {
		last = uuid.Max() // newest first, so the first page starts below the highest ID there is
	}
	// A monitor of another tenant doesn't exist, as far as this caller can tell.
	if _, err := h.store.Monitor(ctx, id); err != nil {
		return nil, coded(err)
	}
	// One more than the page holds says whether there's a page after it.
	checks, err := h.store.Checks(ctx, id, last, size+1)
	if err != nil {
		return nil, coded(err)
	}
	res := &monitorv1.ListChecksResponse{}
	if len(checks) > size {
		checks = checks[:size]
		res.NextPageToken = paging.Token(checks[size-1].ID)
	}
	for _, c := range checks {
		res.Checks = append(res.Checks, checkToProto(c))
	}
	return res, nil
}

func checkToProto(c Check) *monitorv1.Check {
	return &monitorv1.Check{
		Id: c.ID.String(), MonitorId: c.MonitorID.String(), StartedAt: timestamppb.New(c.StartedAt),
		Up: c.Up, StatusCode: int32(c.StatusCode), Error: c.Error, RemoteAddress: c.RemoteAddr,
		Dns: durationpb.New(c.DNS), Connect: durationpb.New(c.Connect), Tls: durationpb.New(c.TLS),
		FirstByte: durationpb.New(c.FirstByte), Total: durationpb.New(c.Total), Skipped: c.Skipped,
	}
}
