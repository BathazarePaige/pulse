package identity

import (
	"slices"
	"testing"

	"connectrpc.com/connect"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/authz"
)

func TestCreateRole(t *testing.T) {
	tm := newTeam(t)
	_, ada := signUp(t, tm.auth, "ada")
	asAda := tm.as(t, ada)
	read, invite := authz.MembersRead, authz.MembersInvite

	tests := []struct {
		name        string
		role        string
		permissions []string
		code        connect.Code
	}{
		{"a role of our own", "recruiter", []string{invite, read, invite}, 0},
		{"the same name again", "recruiter", []string{read}, connect.CodeAlreadyExists},
		{"a built-in name", "owner", []string{read}, connect.CodeAlreadyExists},
		{"a name with spaces", "Team Lead", []string{read}, connect.CodeInvalidArgument},
		{"no permissions", "nothing", nil, connect.CodeInvalidArgument},
		{"a permission we don't have", "typo", []string{"members:invte"}, connect.CodeInvalidArgument},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &identityv1.CreateRoleRequest{Name: tt.role, Permissions: tt.permissions}
			res, err := tm.roles.CreateRole(asAda, req)
			if connect.CodeOf(err) != tt.code && (err != nil || tt.code != 0) {
				t.Fatalf("got %v, want %v", err, tt.code)
			}
			// Stored sorted, and each permission once.
			if err == nil && !slices.Equal(res.GetRole().GetPermissions(), []string{invite, read}) {
				t.Fatalf("got %v", res.GetRole().GetPermissions())
			}
		})
	}
	list, err := tm.roles.ListRoles(asAda, &identityv1.ListRolesRequest{})
	if err != nil || len(list.GetRoles()) != 4 || !list.GetRoles()[0].GetBuiltIn() ||
		list.GetRoles()[3].GetName() != "recruiter" || list.GetRoles()[3].GetBuiltIn() {
		t.Fatalf("got %v, %v, want the three built-in roles and then recruiter", list, err)
	}
}

// A role of the organization's own, from the day it's made to the day it's deleted.
func TestCustomRole(t *testing.T) {
	tm := newTeam(t)
	_, ada := signUp(t, tm.auth, "ada")
	asAda := tm.as(t, ada)
	grace := tm.join(t, tm.invite(t, ada, address("grace"), authz.Member))
	can := func(permission string) bool {
		t.Helper()
		return slices.Contains(mustClaims(t, tm.as(t, grace)).Permissions, permission)
	}
	if can(authz.MembersInvite) {
		t.Fatal("a plain member can invite")
	}

	// A member who can also invite. Ada gives the role to Grace.
	lead, _ := authz.BuiltIn(authz.Member)
	lead = append(lead, authz.MembersInvite)
	create := &identityv1.CreateRoleRequest{Name: "team-lead", Permissions: lead}
	created, err := tm.roles.CreateRole(asAda, create)
	if err != nil {
		t.Fatal(err)
	}
	role := created.GetRole()
	members, _ := tm.members.ListMembers(asAda, &identityv1.ListMembersRequest{})
	graceID := members.GetMembers()[1].GetId()
	change := &identityv1.ChangeRoleRequest{MemberId: graceID, Role: "team-lead"}
	changed, err := tm.members.ChangeRole(asAda, change)
	if err != nil || changed.GetMember().GetRole() != "team-lead" {
		t.Fatalf("got %v, %v", changed, err)
	}
	// Her session is the same one. Its next lookup finds the new permissions.
	if !can(authz.MembersInvite) || can(authz.MembersRemove) {
		t.Fatal("Grace should be able to invite now, and nothing more")
	}

	// She can hand out what she has, and not more than that.
	heidi := &identityv1.InviteMemberRequest{Email: address("heidi"), Role: "team-lead"}
	if _, err := tm.members.InviteMember(tm.as(t, grace), heidi); err != nil {
		t.Fatal(err)
	}
	for _, more := range []string{authz.Admin, authz.Owner} {
		req := &identityv1.InviteMemberRequest{Email: address("mallory"), Role: more}
		_, err := tm.members.InviteMember(tm.as(t, grace), req)
		refused(t, "Grace invites an "+more, err, connect.CodePermissionDenied)
	}
	up := &identityv1.ChangeRoleRequest{MemberId: graceID, Role: authz.Owner}
	_, err = tm.members.ChangeRole(tm.as(t, grace), up)
	refused(t, "Grace makes herself an owner", err, connect.CodePermissionDenied)
	nobody := &identityv1.InviteMemberRequest{Email: address("ivan"), Role: "no-such-role"}
	_, err = tm.members.InviteMember(asAda, nobody)
	refused(t, "a role that doesn't exist", err, connect.CodeNotFound)

	// The role changes, and so does everybody who has it.
	update := &identityv1.UpdateRoleRequest{Id: role.GetId(), Permissions: []string{authz.MembersRead}}
	if _, err := tm.roles.UpdateRole(asAda, update); err != nil {
		t.Fatal(err)
	}
	if can(authz.MembersInvite) {
		t.Fatal("the role lost a permission, and Grace still has it")
	}

	// It can't be deleted while Grace has it, or while Heidi's invitation is waiting.
	del := &identityv1.DeleteRoleRequest{Id: role.GetId()}
	_, err = tm.roles.DeleteRole(asAda, del)
	refused(t, "deleting a role a member has", err, connect.CodeFailedPrecondition)
	back := &identityv1.ChangeRoleRequest{MemberId: graceID, Role: authz.Member}
	if _, err := tm.members.ChangeRole(asAda, back); err != nil {
		t.Fatal(err)
	}
	_, err = tm.roles.DeleteRole(asAda, del)
	refused(t, "deleting a role an invitation has", err, connect.CodeFailedPrecondition)
	waiting, _ := tm.members.ListInvitations(asAda, &identityv1.ListInvitationsRequest{})
	revoke := &identityv1.RevokeInvitationRequest{Id: waiting.GetInvitations()[0].GetId()}
	if _, err := tm.members.RevokeInvitation(asAda, revoke); err != nil {
		t.Fatal(err)
	}
	if _, err := tm.roles.DeleteRole(asAda, del); err != nil {
		t.Fatalf("nobody has the role now, and it still can't be deleted: %v", err)
	}
	_, err = tm.roles.DeleteRole(asAda, del)
	refused(t, "deleting it twice", err, connect.CodeNotFound)
}

// Globex can't use, change or delete a role that Acme made.
func TestRolesBelongToATenant(t *testing.T) {
	tm := newTeam(t)
	_, ada := signUp(t, tm.auth, "ada")
	_, hank := signUp(t, tm.auth, "hank")
	asHank := tm.as(t, hank)
	create := &identityv1.CreateRoleRequest{Name: "support", Permissions: []string{authz.MembersRead}}
	created, err := tm.roles.CreateRole(tm.as(t, ada), create)
	if err != nil {
		t.Fatal(err)
	}
	id := created.GetRole().GetId()

	invite := &identityv1.InviteMemberRequest{Email: address("grace"), Role: "support"}
	_, err = tm.members.InviteMember(asHank, invite)
	refused(t, "Hank invites with Acme's role", err, connect.CodeNotFound)
	update := &identityv1.UpdateRoleRequest{Id: id, Permissions: []string{authz.AuditRead}}
	_, err = tm.roles.UpdateRole(asHank, update)
	refused(t, "Hank changes Acme's role", err, connect.CodeNotFound)
	_, err = tm.roles.DeleteRole(asHank, &identityv1.DeleteRoleRequest{Id: id})
	refused(t, "Hank deletes Acme's role", err, connect.CodeNotFound)
}
