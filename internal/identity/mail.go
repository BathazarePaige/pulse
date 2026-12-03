package identity

import (
	"context"

	notifyv1 "github.com/dev-marker/pulse/gen/pulse/notify/v1"
)

// A Mailer sends the emails that carry a secret link: a verification, a reset,
// an invitation. They can't be events, because an event is kept for a month,
// so identity asks notify for each one, with the caller's token, and notify
// sends it. notify's client is a Mailer.
type Mailer interface {
	SendAccountEmail(
		ctx context.Context, req *notifyv1.SendAccountEmailRequest,
	) (*notifyv1.SendAccountEmailResponse, error)
}
