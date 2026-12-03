package notify

import (
	"github.com/dev-marker/pulse/internal/platform/retention"
)

// Retention is how long notify keeps each kind of data, and why: the list a
// customer is promised, and the one the job runs. The database holds the
// same periods, and refuses to prune any sooner.
var Retention = retention.Policy{
	Service: "notify",
	Rules: []retention.Rule{
		{Table: "inbox", Column: "created_at", Keep: 90 * retention.Day,
			Why: "an inbox item, read or not: three months"},
		{Table: "deliveries", Column: "created_at", Keep: 90 * retention.Day,
			Why: "a record that we emailed somebody: three months"},
		{Table: "notifications", Column: "created_at", Keep: 90 * retention.Day,
			Why: "what we told people: three months, after its emails and inbox items"},
		{Table: "webhook_attempts", Column: "at", Keep: 30 * retention.Day,
			Why: "every try at sending a webhook: a month, long after the last retry"},
		{Table: "webhook_deliveries", Column: "created_at", Keep: 30 * retention.Day,
			Why: "which endpoint got which webhook: as long as its attempts"},
		{Table: "webhook_messages", Column: "created_at", Keep: 30 * retention.Day,
			Why: "the webhook delivery log: as long as its attempts"},
		{Table: "account_emails", Column: "expires_at", Keep: retention.Day,
			Why: "a sign-up or reset email: its link is long dead a day after it expires"},
		retention.Handled, retention.Sent,
	},
}
