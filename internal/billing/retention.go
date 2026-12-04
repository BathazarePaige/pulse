package billing

import (
	"github.com/dev-marker/pulse/internal/platform/retention"
)

// Retention is how long billing keeps each kind of data, and why: the list a
// customer is promised, and the one the job runs. The database holds the
// same periods, and refuses to prune any sooner.
var Retention = retention.Policy{
	Service: "billing",
	Rules: []retention.Rule{
		{Table: "provider_events", Column: "received_at", Keep: 45 * retention.Day,
			Why: "a payment provider's event we handled: longer than it ever retries one"},
		retention.Handled, retention.Sent,
	},
	Kept: map[string]string{
		"invoices":         "tax records: for as long as the law says",
		"invoice_lines":    "the lines of those invoices",
		"usage_statements": "what an invoice's usage line was worked out from",
		"credits":          "money we owe a customer, and what it was spent on: as long as the invoices",
	},
}
