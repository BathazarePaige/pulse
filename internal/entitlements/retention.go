package entitlements

import (
	"github.com/dev-marker/pulse/internal/platform/retention"
)

// Retention is how long entitlements keeps each kind of data, and why: the list a
// customer is promised, and the one the job runs. The database holds the
// same periods, and refuses to prune any sooner.
var Retention = retention.Policy{
	Service: "entitlements",
	Rules: []retention.Rule{
		{Table: "overrides", Column: "expires_at", Keep: 90 * retention.Day,
			Why: "a value staff gave that has ended: three months, so support can see it"},
		retention.Handled, retention.Sent,
	},
	Kept: map[string]string{"flag_changes": "the history of every flag: who changed it, and why"},
}
