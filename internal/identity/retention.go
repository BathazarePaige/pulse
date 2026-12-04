package identity

import (
	"github.com/dev-marker/pulse/internal/platform/retention"
)

// Retention is how long identity keeps each kind of data, and why: the list a
// customer is promised, and the one the job runs. The database holds the
// same periods, and refuses to prune any sooner.
var Retention = retention.Policy{
	Service: "identity",
	Rules: []retention.Rule{
		{Table: "sessions", Column: "expires_at", Keep: retention.Day,
			Why: "a session that's expired opens nothing: a day after, it's gone"},
		{Table: "email_tokens", Column: "expires_at", Keep: retention.Day,
			Why: "a link in an email that's expired works for nobody"},
		{Table: "invitations", Column: "expires_at", Keep: 30 * retention.Day,
			Why: "an unanswered invitation: a month, so an owner sees who didn't"},
		retention.Handled, retention.Sent,
	},
	Kept: map[string]string{
		"organization_moves": "an organization's own history: for the life of the account",
		"exports":            "the record of every copy we gave out: for the life of the account",
		"erasures":           "the evidence of an erasure: for good",
		"holds":              "why an organization is suspended: for as long as it is",
	},
}
