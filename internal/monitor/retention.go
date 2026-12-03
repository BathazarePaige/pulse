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
		retention.Handled,
	},
	Kept: map[string]string{
		"check_results": "every check: they move to ClickHouse next, and go a month at a time",
		"outbox":        "the sweeper clears it every minute",
	},
}
