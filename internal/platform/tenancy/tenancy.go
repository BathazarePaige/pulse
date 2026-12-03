// Package tenancy is the contract for a tenant's whole life. Identity runs two
// workflows, onboarding and offboarding, and each of their steps is done by
// the service that owns what it changes, on that service's own task queue. A
// workflow only knows a step's name and queue, and what it's given, from here.
package tenancy

import (
	"time"
	"uuid"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/worker"
)

// Queue is where identity's worker runs the workflows, and identity's own steps.
const Queue = "lifecycle"

// SignalReopen brings a closed organization back, while it's kept.
const SignalReopen = "reopen"

// A Step is one piece of work in one service: its name, and the task queue
// that service's worker listens on.
type Step struct {
	Name, Queue string
}

// Every step, by the service that does it.
var (
	// identity: the organization's state.
	Activate = Step{"identity.Activate", Queue}
	Fail     = Step{"identity.Fail", Queue}
	Closing  = Step{"identity.Closing", Queue}
	SignOut  = Step{"identity.SignOut", Queue}
	Close    = Step{"identity.Close", Queue}
	Reopen   = Step{"identity.Reopen", Queue}
	Expire   = Step{"identity.Expire", Queue}

	// billing: the subscription, and the payment provider.
	StartTrial         = Step{"billing.StartTrial", "billing"}
	OpenAccount        = Step{"billing.OpenAccount", "billing"}
	EndSubscription    = Step{"billing.EndSubscription", "billing"}
	ResumeSubscription = Step{"billing.ResumeSubscription", "billing"}

	// entitlements: what the plan allows, from the first second.
	Grant  = Step{"entitlements.Grant", "entitlements"}
	Revoke = Step{"entitlements.Revoke", "entitlements"}

	// notify: who to write to, what we write, and the webhook endpoints.
	Learn            = Step{"notify.Learn", "notify"}
	Welcome          = Step{"notify.Welcome", "notify"}
	SetupFailed      = Step{"notify.SetupFailed", "notify"}
	Goodbye          = Step{"notify.Goodbye", "notify"}
	DisableEndpoints = Step{"notify.DisableEndpoints", "notify"}
	EnableEndpoints  = Step{"notify.EnableEndpoints", "notify"}

	// monitor: the schedule.
	StopMonitors  = Step{"monitor.StopMonitors", "monitor"}
	StartMonitors = Step{"monitor.StartMonitors", "monitor"}
)

// Moving secrets onto each organization's newest data key, in every service
// that seals any: out of plaintext once, and after every rotation.
var (
	Organizations = Step{"identity.Organizations", Queue}
	SealPeople    = Step{"identity.SealPeople", Queue}
	SealIdentity  = Step{"identity.Seal", Queue}
	SealNotify    = Step{"notify.Seal", "notify"}
)

// Sealers are the services that seal an organization's secrets.
var Sealers = []Step{SealIdentity, SealNotify}

// A SealRun is one run of the Seal workflow.
type SealRun struct {
	Orgs  []uuid.UUID // just these organizations; none means every one
	After uuid.UUID   // in a run over every organization: the last one done
	Done  int         // secrets sealed by the runs before this one
}

// SealID is a run's ID: one at a time over every organization.
const SealID = "seal/every-organization"

// Erasing an organization for good: keys first, then every service's rows.
var (
	DestroyIdentityKeys = Step{"identity.DestroyKeys", Queue}
	DestroyNotifyKeys   = Step{"notify.DestroyKeys", "notify"}

	EraseIdentity     = Step{"identity.Erase", Queue}
	EraseNotify       = Step{"notify.Erase", "notify"}
	EraseMonitor      = Step{"monitor.Erase", "monitor"}
	EraseBilling      = Step{"billing.Erase", "billing"}
	EraseEntitlements = Step{"entitlements.Erase", "entitlements"}
	EraseMetering     = Step{"metering.Erase", "metering"}
	EraseAudit        = Step{"audit.Erase", "audit"}

	Erased = Step{"identity.Erased", Queue}
)

// KeyHolders destroy an organization's data keys. Erasers delete its rows.
var (
	KeyHolders = []Step{DestroyIdentityKeys, DestroyNotifyKeys}
	Erasers    = []Step{EraseIdentity, EraseNotify, EraseMonitor, EraseBilling,
		EraseEntitlements, EraseMetering, EraseAudit}
)

// Removed is what one step of an erasure did: the rows it deleted, by
// table, what it kept on purpose and why, and when it finished. Counts and
// names only, because it's kept as evidence.
type Removed struct {
	Step string
	Rows map[string]int64
	Kept map[string]string
	At   time.Time
}

// ErasureID is an organization's erasure: there's only ever one.
func ErasureID(org uuid.UUID) string { return "erasure/" + org.String() }

// An Org is what every step is given: the organization, and its owner.
type Org struct {
	ID    uuid.UUID
	Name  string
	Slug  string
	Owner uuid.UUID
	Email string // the owner's address
}

// A Subscription is what billing started or ended, so that a later step can
// see it, or put it back.
type Subscription struct {
	ID     uuid.UUID
	Plan   string
	Price  string
	Status string
	End    time.Time // when its trial or its period ends
}

// Register puts a service's steps on its worker, under the names the
// workflows ask for.
func Register(w worker.Registry, steps map[Step]any) {
	for step, fn := range steps {
		w.RegisterActivityWithOptions(fn, activity.RegisterOptions{Name: step.Name})
	}
}

// OnboardingID and OffboardingID are the workflows' IDs: one per
// organization, with the tenant in it, like every workflow ID in Pulse.
func OnboardingID(org uuid.UUID) string  { return "onboarding/" + org.String() }
func OffboardingID(org uuid.UUID) string { return "offboarding/" + org.String() }
