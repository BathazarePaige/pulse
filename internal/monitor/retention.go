package monitor

import (
	"time"

	"github.com/dev-marker/pulse/internal/platform/idempotency"
	"github.com/dev-marker/pulse/internal/platform/retention"
)

// Retention is how long monitor keeps each kind of data, and why: the list a
// customer is promised, and the one the job runs. The database holds the
// same periods, and refuses to prune any sooner.
var Retention = retention.Policy{
	Service: "monitor",
	Rules: []retention.Rule{
		{Table: "idempotency_keys", Column: "created_at", Keep: idempotency.Keep + time.Hour,
			Why: "a request we answered: the day the API promises, and an hour more"},
		{Table: "check_results", Column: "due_at", Keep: 7 * retention.Day, Whole: true,
			Why: "a check, row by row: the week the product reads, and the long history is in analytics"},
		retention.Handled,
	},
	Kept: map[string]string{
		"outbox": "the sweeper clears it every minute",
	},
}
