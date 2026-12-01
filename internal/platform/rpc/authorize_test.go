package rpc

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"uuid"

	"connectrpc.com/connect"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/gen/pulse/identity/v1/identityv1connect"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/authz"
)

// team is a MemberService that counts how often ListMembers ran. Its contract
// asks for members:read.
type team struct {
	identityv1connect.UnimplementedMemberServiceHandler
	ran int
}

func (s *team) ListMembers(
	context.Context, *identityv1.ListMembersRequest,
) (*identityv1.ListMembersResponse, error) {
	s.ran++
	return &identityv1.ListMembersResponse{}, nil
}

func TestAuthorize(t *testing.T) {
	tests := []struct {
		name        string
		permissions []string
		allowed     bool
	}{
		{"exactly the permission", []string{authz.MembersRead}, true},
		{"the permission, among others", []string{authz.BillingRead, authz.MembersRead}, true},
		{"other permissions", []string{authz.MembersInvite, authz.RolesManage}, false},
		{"none at all", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &team{}
			url, logs := serveMux(t, func(mux *http.ServeMux, opts connect.HandlerOption) {
				mux.Handle(identityv1connect.NewMemberServiceHandler(svc, opts))
			})
			token, err := signer.Sign(authn.Claims{
				Tenant: uuid.NewV7(), Subject: "grace", Permissions: tt.permissions,
			})
			if err != nil {
				t.Fatal(err)
			}
			client := NewClient(identityv1connect.NewMemberServiceClient, url, quiet)
			ctx := authn.WithToken(t.Context(), token)
			_, err = client.ListMembers(ctx, &identityv1.ListMembersRequest{})
			if tt.allowed {
				if err != nil || svc.ran != 1 {
					t.Fatalf("got %v, and the handler ran %d times", err, svc.ran)
				}
				return
			}
			var cerr *connect.Error
			if !errors.As(err, &cerr) || cerr.Code() != connect.CodePermissionDenied || svc.ran != 0 {
				t.Fatalf("got %v, and the handler ran %d times, want permission_denied", err, svc.ran)
			}
			// The caller hears which permission, and so does our log, with who asked.
			if !strings.Contains(cerr.Message(), authz.MembersRead) {
				t.Fatalf("the caller isn't told what's missing: %s", cerr.Message())
			}
			logged := []string{`"msg":"rpc denied"`, `"missing":"members:read"`, `"subject":"grace"`}
			for _, want := range logged {
				if !strings.Contains(logs.String(), want) {
					t.Fatalf("the log should have %s, got %s", want, logs)
				}
			}
		})
	}
}

// A call whose contract declares no rule is refused, even for a caller with
// every permission there is. A forgotten option must never mean "open".
func TestNoRuleMeansNo(t *testing.T) {
	ran := false
	url, logs := serveMux(t, func(mux *http.ServeMux, opts connect.HandlerOption) {
		get := func(
			context.Context, *identityv1.GetOrganizationRequest,
		) (*identityv1.GetOrganizationResponse, error) {
			ran = true
			return &identityv1.GetOrganizationResponse{}, nil
		}
		mux.Handle("/test.v1.Bare/Get", connect.NewUnaryHandlerSimple("/test.v1.Bare/Get", get, opts))
	})
	token, err := signer.Sign(authn.Claims{Subject: "ada", Permissions: authz.All})
	if err != nil {
		t.Fatal(err)
	}
	client := connect.NewClient[identityv1.GetOrganizationRequest, identityv1.GetOrganizationResponse](
		httpClient, url+"/test.v1.Bare/Get", connect.WithInterceptors(bearer()))
	req := connect.NewRequest(&identityv1.GetOrganizationRequest{})
	_, err = client.CallUnary(authn.WithToken(t.Context(), token), req)
	if connect.CodeOf(err) != connect.CodePermissionDenied || ran {
		t.Fatalf("got %v, and the handler ran: %v", err, ran)
	}
	if !strings.Contains(logs.String(), "rpc has no rule") {
		t.Fatalf("the log should say why, got %s", logs)
	}
}
