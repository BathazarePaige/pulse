package audit

import (
	"github.com/dev-marker/pulse/internal/platform/retention"
)

// Retention is how long audit keeps each kind of data, and why: the list a
// customer is promised, and the one the job runs. The database holds the
// same periods, and refuses to prune any sooner.
var Retention = retention.Policy{
	Service: "audit",
	Rules:   []retention.Rule{retention.Handled, retention.Sent},
	Kept: map[string]string{
		"entries":       "the audit trail: for the life of the account",
		"checkpoints":   "the signatures over the trail: as long as the trail",
		"erased_trails": "the record that an erased trail existed: for good",
	},
}
