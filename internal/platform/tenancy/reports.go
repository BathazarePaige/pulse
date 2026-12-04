package tenancy

import (
	"crypto/sha256"
	"time"
	"uuid"
)

// The reports that go out on a schedule: each customer's week of monitors,
// and Pulse's own numbers for the people who run it. The workflows are
// analytics'; each step runs in the service that has what it needs.
var (
	Reportable   = Step{"identity.Reportable", Queue}
	MonitorNames = Step{"monitor.Names", "monitor"}
	WriteWeek    = Step{"analytics.WriteWeek", "analytics"}
	MailWeek     = Step{"notify.MailWeek", "notify"}
	CountWeek    = Step{"analytics.CountWeek", "analytics"}
	MailNumbers  = Step{"notify.MailNumbers", "notify"}
)

// A WeeklyRun is one run of the workflow that sends every customer their
// week: the Monday it starts on, and the last organization it has started.
type WeeklyRun struct {
	Week  time.Time
	After uuid.UUID
}

// A Week is one organization's week of monitors, as its email tells it.
type Week struct {
	Org       uuid.UUID
	From, To  time.Time
	Monitors  []MonitorWeek
	Slowest   string // the monitor with the highest p95
	Incidents int    // runs of failed checks, on every monitor
	Link      string // the week as a CSV, behind a signed link
	Expires   time.Time
}

// A MonitorWeek is one monitor's week.
type MonitorWeek struct {
	Name      string
	Checks    int64
	Uptime    float64 // percent
	P95       float64 // milliseconds
	Incidents int
}

// WeekID is one organization's report for the week that starts on week.
func WeekID(org uuid.UUID, week time.Time) string {
	return "weekly-report/" + org.String() + "/" + week.Format(time.DateOnly)
}

// ReportID names the file of one organization's week, the same every time
// it's asked for, so a step that runs again writes the same file.
func ReportID(org uuid.UUID, week time.Time) (id uuid.UUID) {
	sum := sha256.Sum256([]byte(WeekID(org, week)))
	copy(id[:], sum[:16])
	id[6], id[8] = id[6]&0x0f|0x80, id[8]&0x3f|0x80 // version 8: made from a name
	return id
}

// Numbers is Pulse's own week, for its founders: the month so far, the
// month before, and the year.
type Numbers struct {
	Month, Last            time.Time
	MRR, LastMRR           int64 // minor units
	New, Churn             int64 // this month so far
	Customers              int32
	Lost                   int32
	TrialsEnded, Converted int32
}
