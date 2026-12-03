package hooks

import (
	"time"

	meteringv1 "github.com/dev-marker/pulse/gen/pulse/metering/v1"
	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// The event types a customer's systems can hear about. Each one is a promise:
// its name and the fields of its data stay as they are, for years. We may add
// a field, and never rename or remove one.
const (
	MonitorDown  = "monitor.down"
	MonitorUp    = "monitor.up"
	QuotaReached = "quota.reached"
	Test         = "webhook.test" // only ever sent when somebody asks for one
)

// Types is every type an endpoint can choose.
var Types = []string{MonitorDown, MonitorUp, QuotaReached}

// Payload is the body of every webhook: what happened, when, and its data.
type Payload struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Data      any       `json:"data"`
}

// The data of each type, built by hand from our own events. Those change
// whenever we like: these don't.
type (
	// Down is a monitor that failed as many checks in a row as it takes.
	Down struct {
		MonitorID string    `json:"monitor_id"`
		Name      string    `json:"name"`
		Error     string    `json:"error"`
		Since     time.Time `json:"since"`
		CheckedAt time.Time `json:"checked_at"`
	}
	// Up is a monitor that answered again, and how long it was down.
	Up struct {
		MonitorID   string    `json:"monitor_id"`
		Name        string    `json:"name"`
		DownSince   time.Time `json:"down_since"`
		DownSeconds int64     `json:"down_seconds"`
		CheckedAt   time.Time `json:"checked_at"`
	}
	// Quota is a share of a billing period's checks, used up.
	Quota struct {
		Meter     string    `json:"meter"`
		Percent   int32     `json:"percent"`
		Used      int64     `json:"used"`
		Included  int64     `json:"included"`
		Hard      bool      `json:"hard"`
		PeriodEnd time.Time `json:"period_end"`
	}
	// Note is the data of a test.
	Note struct {
		Note string `json:"note"`
	}
)

// public turns one of our events into its type and data for customers. An
// event they can't hear about gives "".
func public(e events.Event) (string, any, error) {
	switch e.Type {
	case events.MonitorDown:
		var m monitorv1.MonitorDown
		if err := e.Decode(&m); err != nil {
			return "", nil, err
		}
		since, at := m.GetSince().AsTime(), m.GetCheckedAt().AsTime()
		return MonitorDown, Down{m.GetMonitorId(), m.GetName(), m.GetError(), since, at}, nil
	case events.MonitorUp:
		var m monitorv1.MonitorUp
		if err := e.Decode(&m); err != nil {
			return "", nil, err
		}
		since, at := m.GetDownSince().AsTime(), m.GetCheckedAt().AsTime()
		down := int64(at.Sub(since).Seconds())
		return MonitorUp, Up{m.GetMonitorId(), m.GetName(), since, down, at}, nil
	case events.QuotaReached:
		var q meteringv1.QuotaReached
		if err := e.Decode(&q); err != nil {
			return "", nil, err
		}
		end := q.GetPeriodEnd().AsTime()
		quota := Quota{q.GetMeter(), q.GetPercent(), q.GetUsed(), q.GetIncluded(), q.GetHard(), end}
		return QuotaReached, quota, nil
	}
	return "", nil, nil
}
