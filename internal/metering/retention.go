package metering

import (
	"github.com/dev-marker/pulse/internal/platform/retention"
)

// Retention is how long metering keeps each kind of data, and why: the list a
// customer is promised, and the one the job runs. The database holds the
// same periods, and refuses to prune any sooner.
var Retention = retention.Policy{
	Service: "metering",
	Rules: []retention.Rule{
		{Table: "periods", Column: "closed_at", Keep: 396 * retention.Day,
			Why: "a closed billing period: thirteen months, like the usage it counted"},
		retention.Handled, retention.Sent,
	},
	Kept: map[string]string{"usage_events": "thirteen months, by ClickHouse's own TTL"},
}
