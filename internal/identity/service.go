package identity

import (
	"connectrpc.com/connect"

	"github.com/dev-marker/pulse/gen/pulse/identity/v1/identityv1connect"
	"github.com/dev-marker/pulse/internal/platform/server"
)

// Mount serves identity's whole contract on srv. Every service in it goes behind
// opts, so the test next to this file can prove that none of them was forgotten.
func Mount(
	srv *server.Server, orgs Store, members *MemberHandler, roles *RoleHandler, auth *AuthHandler,
	sso *SSOHandler, keys *APIKeyHandler, life *LifecycleHandler, exports *ExportHandler,
	opts connect.HandlerOption,
) {
	srv.Handle(identityv1connect.NewOrganizationServiceHandler(NewHandler(orgs), opts))
	srv.Handle(identityv1connect.NewMemberServiceHandler(members, opts))
	srv.Handle(identityv1connect.NewRoleServiceHandler(roles, opts))
	srv.Handle(identityv1connect.NewAuthServiceHandler(auth, opts))
	srv.Handle(identityv1connect.NewSSOServiceHandler(sso, opts))
	srv.Handle(identityv1connect.NewAPIKeyServiceHandler(keys, opts))
	srv.Handle(identityv1connect.NewLifecycleServiceHandler(life, opts))
	srv.Handle(identityv1connect.NewExportServiceHandler(exports, opts))
}

// MountStaff serves the calls only Pulse's staff can make.
func MountStaff(srv *server.Server, staff *StaffHandler, opts connect.HandlerOption) {
	srv.Handle(identityv1connect.NewStaffServiceHandler(staff, opts))
}
