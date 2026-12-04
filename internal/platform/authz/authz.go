// Package authz is what a caller may do: the permissions Pulse knows, the roles
// every organization starts with, and the rule each RPC declares in its contract.
package authz

import (
	"slices"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	authzv1 "github.com/dev-marker/pulse/gen/pulse/authz/v1"
)

// A permission is a verb on a thing. This is every one Pulse has, and the
// contracts may ask for no other.
const (
	MembersRead   = "members:read"   // see the team, its invitations and its roles
	MembersInvite = "members:invite" // invite somebody, or take an invitation back
	MembersRemove = "members:remove" // take somebody off the team
	RolesManage   = "roles:manage"   // make roles, and decide who has which
	MonitorsRead  = "monitors:read"
	MonitorsWrite = "monitors:write"
	BillingRead   = "billing:read"
	BillingManage = "billing:manage" // change the plan, and the card that pays for it
	APIKeysManage = "apikeys:manage"
	AuditRead     = "audit:read"
	SSOManage     = "sso:manage" // connect an identity provider, and require it
	UsageRead     = "usage:read" // see what the organization has used: counts, never money
	// webhook endpoints, their secrets, and the log of what was sent to them
	WebhooksManage = "webhooks:manage"
	AccountClose   = "account:close" // close the organization, or bring it back while it's kept
	DataExport     = "data:export"   // a copy of everything Pulse holds about the organization
)

// All is every permission, in the order we show them.
var All = []string{
	MembersRead, MembersInvite, MembersRemove, RolesManage, MonitorsRead, MonitorsWrite,
	BillingRead, BillingManage, APIKeysManage, AuditRead, SSOManage, UsageRead, WebhooksManage,
	AccountClose, DataExport,
}

// Keys is every permission an API key can carry: what the public API does.
// The team, the keys themselves and the bill are for a person, signed in.
// A security team's tools read the audit trail with a key.
var Keys = []string{MonitorsRead, MonitorsWrite, AuditRead}

// Staff permissions are for the people who run Pulse. They're in no role, and
// an organization can't put one in a role of its own, because Known says no.
// Only a token that staff sign carries them.
const (
	EntitlementsOverride = "entitlements:override" // give one organization a value of its own
	FlagsWrite           = "flags:write"           // turn a feature flag on or off, for some or for all
	MetricsRead          = "metrics:read"          // Pulse's own numbers, across every customer
	TenantsRead          = "tenants:read"          // find an organization, and see it across services
	TenantsHold          = "tenants:hold"          // suspend an organization, or lift our hold
	TenantsAct           = "tenants:act"           // work inside an organization, reading only
	TenantsWrite         = "tenants:write"         // and change things there, when asked for
	BillingAdjust        = "billing:adjust"        // give a credit, or change a plan by hand
)

// Staff is every staff permission.
var Staff = []string{
	EntitlementsOverride, FlagsWrite, MetricsRead, TenantsRead, TenantsHold, TenantsAct, TenantsWrite,
	BillingAdjust,
}

// IsStaff reports whether p is a staff permission.
func IsStaff(p string) bool {
	return slices.Contains(Staff, p)
}

// The roles of Pulse's own staff. A member of staff has exactly one.
const (
	Support  = "support"  // answers customers: looks, and works inside an account
	Billing  = "billing"  // gives credits, and changes plans by hand
	Engineer = "engineer" // flips flags, and gives an organization a value of its own
	Lead     = "lead"     // all of it, and the only one who suspends
)

// StaffRoles is every staff role.
var StaffRoles = []string{Support, Billing, Engineer, Lead}

// staffRoles is what each of them may do. Like the customers' roles, it's code.
var staffRoles = map[string][]string{
	Support:  {TenantsRead, TenantsAct},
	Billing:  {TenantsRead, BillingAdjust},
	Engineer: {TenantsRead, FlagsWrite, EntitlementsOverride, MetricsRead},
	Lead:     Staff,
}

// StaffRole returns the permissions of a staff role, and false for any other name.
func StaffRole(role string) ([]string, bool) {
	perms, ok := staffRoles[role]
	return slices.Clone(perms), ok
}

// Acting is what staff may do inside an organization: they read what its
// owner could read. Writing adds the one thing support is asked to fix.
var (
	Acting      = []string{MembersRead, MonitorsRead, BillingRead, UsageRead, AuditRead}
	ActingWrite = append(slices.Clone(Acting), MonitorsWrite)
)

// Known reports whether p is a permission Pulse has.
func Known(p string) bool {
	return slices.Contains(All, p)
}

// The roles every organization has from its first day.
const (
	Owner  = "owner"
	Admin  = "admin"
	Member = "member"
)

// Roles is the built-in roles, from the one that can do the most to the least.
var Roles = []string{Owner, Admin, Member}

// builtIn is what each of them may do. It's code and not rows in a table, so
// the day a new service brings a permission, every owner has it with the deploy.
var builtIn = map[string][]string{
	Owner:  All,
	Admin:  without(All, BillingManage, SSOManage, AccountClose, DataExport),
	Member: {MembersRead, MonitorsRead, MonitorsWrite, UsageRead},
}

// BuiltIn returns the permissions of a built-in role, and false for any other name.
func BuiltIn(role string) ([]string, bool) {
	perms, ok := builtIn[role]
	return slices.Clone(perms), ok
}

// Covers reports whether have includes every permission in want.
func Covers(have, want []string) bool {
	for _, p := range want {
		if !slices.Contains(have, p) {
			return false
		}
	}
	return true
}

func without(perms []string, drop ...string) []string {
	return slices.DeleteFunc(slices.Clone(perms), func(p string) bool {
		return slices.Contains(drop, p)
	})
}

// A Rule is what an RPC's contract says about who may call it.
type Rule struct {
	Permission string   // the permission the caller's token must carry
	Open       bool     // no permission, on purpose
	Public     bool     // no token either: a service asks before it has one
	Callers    []string // only these services, each proving which one it is
}

// RuleOf reads the rule a method declares. It's false for a method that
// declares none, and for one that declares more than one.
func RuleOf(method protoreflect.MethodDescriptor) (Rule, bool) {
	var rule Rule
	if method == nil {
		return rule, false
	}
	opts := method.Options()
	rule.Permission, _ = proto.GetExtension(opts, authzv1.E_Requires).(string)
	rule.Open, _ = proto.GetExtension(opts, authzv1.E_Open).(bool)
	rule.Public, _ = proto.GetExtension(opts, authzv1.E_Public).(bool)
	rule.Callers, _ = proto.GetExtension(opts, authzv1.E_Callers).([]string)
	declared := 0
	for _, says := range []bool{rule.Permission != "", rule.Open, rule.Public, len(rule.Callers) > 0} {
		if says {
			declared++
		}
	}
	return rule, declared == 1
}
