package notify

import (
	"time"

	"github.com/dev-marker/pulse/internal/platform/authz"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
)

// A Topic is what a person can turn off, one channel at a time. To is who
// hears about it unless they say otherwise: the roles it's for, or everybody
// when it names none.
type Topic struct {
	Name     string
	To       []string
	Required bool // nobody may turn it off
}

// Every topic, and who it's for. This is the one place that rule is written.
var (
	Monitors = Topic{Name: "monitors"}
	Usage    = Topic{Name: "usage", To: []string{authz.Owner, authz.Admin}}
	Billing  = Topic{Name: "billing", To: []string{authz.Owner, authz.Admin}, Required: true}
	Account  = Topic{Name: "account", To: []string{authz.Owner}, Required: true}
	Webhooks = Topic{Name: "webhooks", To: []string{authz.Owner, authz.Admin}}
	Reports  = Topic{Name: "reports"}
)

// Topics is every topic, in the order people see them.
var Topics = []Topic{Monitors, Usage, Billing, Account, Webhooks, Reports}

// Channels is every way we tell somebody.
var Channels = []string{"email", "inbox"}

// A Kind is one sort of message: its template, and the topic it's part of.
type Kind struct {
	Name  string
	Topic Topic
}

// Every kind of notification. A new one is a line here, and a template.
var (
	MonitorDown      = Kind{"monitor_down", Monitors}
	MonitorUp        = Kind{"monitor_up", Monitors}
	QuotaReached     = Kind{"quota_reached", Usage}
	PaymentFailed    = Kind{"payment_failed", Billing}
	AccountSuspended = Kind{"account_suspended", Billing}
	AccountRestored  = Kind{"account_restored", Billing}
	Welcome          = Kind{"welcome", Account}
	SetupFailed      = Kind{"setup_failed", Account}
	AccountClosed    = Kind{"account_closed", Account}
	EndpointDisabled = Kind{"endpoint_disabled", Webhooks}
	WeeklyReport     = Kind{"weekly_report", Reports}
	StaffIn          = Kind{"staff_in", Account}  // a member of our staff is working inside it
	StaffOut         = Kind{"staff_out", Account} // and has stopped
)

// What each template is given: a small struct per kind, so a field that's
// missing is a compile error here, or a failed test, and never a blank in
// somebody's inbox.
type (
	// Alerts is one monitor that went down or came back, or many together.
	Alerts struct {
		Org      string
		Monitors []Alert
	}
	Alert struct {
		Name    string
		Error   string        // why it's down, in the check's words
		Since   time.Time     // the first check that failed
		DownFor time.Duration // how long it was down, once it's back
	}
	// Payment is a try at an invoice that failed, and what happens next.
	Payment struct {
		Org         string
		Invoice     int64
		Attempt     int32
		NextAttempt time.Time // zero: there's no next try
		SuspendAt   time.Time // zero: no suspension is coming
	}
	// Quota is a share of a period's checks that's used up.
	Quota struct {
		Org            string
		Percent        int32
		Used, Included int64
		Hard           bool
		Resets         time.Time
	}
	// Org is a message about an organization, with nothing else to say.
	Org struct {
		Org string
	}
	// Link is an email with a secret link in it, and when the link stops working.
	Link struct {
		Link    string
		Expires time.Time
	}
	// Invite is an invitation to join an organization.
	Invite struct {
		Org, By, Link string
		Expires       time.Time
	}
	// Ready is a copy of an organization that's ready, and its link.
	Ready struct {
		Org, Link, Size string
		Expires         time.Time
	}
	// Endpoint is a webhook endpoint we stopped sending to, and why.
	Endpoint struct {
		Org, URL, Why string
	}
	// Kept is an organization that's closed, and until when it's kept.
	Kept struct {
		Org   string
		Until time.Time
	}
	Weekly struct {
		Org string
		tenancy.Week
	}
	// Staffed is a member of Pulse's staff working inside an organization.
	Staffed struct {
		Org, Staff, Reason string
		Until              time.Time // zero, once it's over
	}
)

// data returns a value of the kind's own struct, for its stored data to be
// read back into.
func (k Kind) data() any {
	switch k.Name {
	case MonitorDown.Name, MonitorUp.Name:
		return new(Alerts)
	case PaymentFailed.Name:
		return new(Payment)
	case QuotaReached.Name:
		return new(Quota)
	case EndpointDisabled.Name:
		return new(Endpoint)
	case AccountClosed.Name:
		return new(Kept)
	case WeeklyReport.Name:
		return new(Weekly)
	case StaffIn.Name, StaffOut.Name:
		return new(Staffed)
	}
	return new(Org)
}

// kinds finds a kind by its name.
var kinds = map[string]Kind{}

func init() {
	for _, k := range []Kind{
		MonitorDown, MonitorUp, QuotaReached, PaymentFailed, AccountSuspended, AccountRestored, Welcome,
		EndpointDisabled, SetupFailed, AccountClosed, WeeklyReport, StaffIn, StaffOut,
	} {
		kinds[k.Name] = k
	}
}
