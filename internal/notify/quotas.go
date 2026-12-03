package notify

import (
	"fmt"

	meteringv1 "github.com/dev-marker/pulse/gen/pulse/metering/v1"
)

// quotaEmail is the message for an organization that has used most of its
// checks for the period, or all of them. It has the numbers, and no link.
func quotaEmail(org string, q *meteringv1.QuotaReached) (subject, body string) {
	used := fmt.Sprintf("%s has used %d of the %d checks its plan includes this period.",
		org, q.GetUsed(), q.GetIncluded())
	resets := "The count starts again on " + when(q.GetPeriodEnd()) + "."
	switch {
	case q.GetPercent() < 100:
		return fmt.Sprintf("%s has used %d%% of its checks", org, q.GetPercent()),
			page("Most of this period's checks are used", used, resets)
	case q.GetHard():
		return org + " has used all of its checks", page("Your checks are paused",
			used, "Until then, scheduled checks are skipped, and each one is marked as skipped.",
			resets, "To keep checking, log in to Pulse, and move up to Pro under Billing.")
	}
	return org + " has used all of its checks", page("Your checks keep running",
		used, "Checks over that are billed on your next invoice, for every thousand that's started.",
		resets)
}
