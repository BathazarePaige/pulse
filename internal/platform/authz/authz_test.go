package authz

import (
	"slices"
	"testing"
)

// Who may do what, written down by hand. Changing a role's permissions in
// authz.go without changing this table fails the build, and that's the point:
// it takes two edits, and a reviewer sees both.
func TestBuiltInRoles(t *testing.T) {
	matrix := []struct {
		permission           string
		owner, admin, member bool
	}{
		{MembersRead, true, true, true},
		{MembersInvite, true, true, false},
		{MembersRemove, true, true, false},
		{RolesManage, true, true, false},
		{MonitorsRead, true, true, true},
		{MonitorsWrite, true, true, true},
		{BillingRead, true, true, false},
		{BillingManage, true, false, false},
		{APIKeysManage, true, true, false},
		{AuditRead, true, true, false},
		{SSOManage, true, false, false},
		{UsageRead, true, true, true},
		{WebhooksManage, true, true, false},
		{AccountClose, true, false, false},
		{DataExport, true, false, false},
	}
	if len(matrix) != len(All) {
		t.Fatalf("the matrix has %d permissions, and Pulse has %d", len(matrix), len(All))
	}
	for _, row := range matrix {
		if !Known(row.permission) {
			t.Fatalf("%s is in the matrix, and it isn't a permission", row.permission)
		}
		want := map[string]bool{Owner: row.owner, Admin: row.admin, Member: row.member}
		for _, role := range Roles {
			perms, _ := BuiltIn(role)
			if got := slices.Contains(perms, row.permission); got != want[role] {
				t.Errorf("%s can %s: %v, and the matrix says %v", role, row.permission, got, want[role])
			}
		}
	}
	if _, ok := BuiltIn("billing-manager"); ok {
		t.Fatal("a role that isn't built in has built-in permissions")
	}
}

// A caller can't change a built-in role by changing the slice they were given.
func TestBuiltInIsACopy(t *testing.T) {
	perms, _ := BuiltIn(Member)
	perms[0] = BillingManage
	if again, _ := BuiltIn(Member); slices.Contains(again, BillingManage) {
		t.Fatal("a member can manage billing now")
	}
}

func TestCovers(t *testing.T) {
	admin, _ := BuiltIn(Admin)
	member, _ := BuiltIn(Member)
	if !Covers(admin, member) || Covers(member, admin) || !Covers(member, nil) {
		t.Fatal("an admin covers a member, a member doesn't cover an admin, and anybody covers nothing")
	}
}

// A staff permission is in no role, an organization can't put it in one of
// its own, and no API key may carry it.
func TestStaffPermissionsAreStaffOnly(t *testing.T) {
	for _, p := range Staff {
		for _, role := range Roles {
			if perms, _ := BuiltIn(role); slices.Contains(perms, p) {
				t.Errorf("%s has %s", role, p)
			}
		}
		if Known(p) {
			t.Errorf("%s could go in a custom role", p)
		}
		if slices.Contains(Keys, p) {
			t.Errorf("an API key could carry %s", p)
		}
	}
}

// What each of Pulse's staff roles may do, written down by hand, like the
// customers' roles. Only the lead suspends, and support works inside accounts.
func TestStaffRoles(t *testing.T) {
	want := map[string][]string{
		Support:  {TenantsRead, TenantsAct},
		Billing:  {TenantsRead, BillingAdjust},
		Engineer: {TenantsRead, FlagsWrite, EntitlementsOverride, MetricsRead},
		Lead:     Staff,
	}
	for _, role := range StaffRoles {
		got, ok := StaffRole(role)
		if !ok || !slices.Equal(got, want[role]) {
			t.Errorf("%s: got %v, want %v", role, got, want[role])
		}
		if slices.ContainsFunc(got, func(p string) bool { return !IsStaff(p) }) {
			t.Errorf("%s has a customer's permission", role)
		}
	}
	if _, ok := StaffRole(Owner); ok {
		t.Error("a customer's role is a staff role")
	}
	// Inside an account, staff get a customer's permissions, and never a staff one.
	if slices.ContainsFunc(ActingWrite, IsStaff) || !Covers(ActingWrite, Acting) {
		t.Error("an access can carry a staff permission, or writing doesn't cover reading")
	}
}
