package rpc

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"uuid"

	"connectrpc.com/connect"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/gen/pulse/identity/v1/identityv1connect"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// These tests sign the way the gateway does, and their handlers check the way a service does.
var (
	signer = authn.NewSigner(authn.NewKey())
	tokens = authn.NewVerifier(signer.Keys())
)

// signed returns a context that carries a fresh token for no tenant.
func signed(t *testing.T) context.Context {
	return signedBy(t, signer, uuid.Nil())
}

// signedBy returns a context that carries a token for a tenant, signed by s.
func signedBy(t *testing.T, s *authn.Signer, tenantID uuid.UUID) context.Context {
	t.Helper()
	token, err := s.Sign(authn.Claims{Tenant: tenantID, Subject: "ada"})
	if err != nil {
		t.Fatal(err)
	}
	return authn.WithToken(t.Context(), token)
}

func TestAuthenticate(t *testing.T) {
	acme := uuid.NewV7()
	stranger := authn.NewSigner(authn.NewKey())
	tests := []struct {
		name    string
		ctx     context.Context
		refused bool
		tenant  uuid.UUID // what the handler should find in its context
		logged  string
	}{
		{"a token for Acme", signedBy(t, signer, acme), false, acme, `"tenant":"` + acme.String()},
		{"a token for no tenant", signed(t), false, uuid.Nil(), `"msg":"rpc"`},
		{"no token", t.Context(), true, uuid.Nil(), `"why":"no token"`},
		{"a token we didn't sign", signedBy(t, stranger, acme), true, uuid.Nil(), "unknown key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var ran bool
			var got uuid.UUID
			var who authn.Claims
			url, logs := serve(t, func(ctx context.Context) error {
				ran = true
				got, _ = tenant.From(ctx)
				who, _ = authn.From(ctx)
				return nil
			})
			client := NewClient(identityv1connect.NewOrganizationServiceClient, url, quiet)
			_, err := client.GetOrganization(tt.ctx, &identityv1.GetOrganizationRequest{})
			refused := connect.CodeOf(err) == connect.CodeUnauthenticated
			if refused != tt.refused || ran == refused {
				t.Fatalf("got %v, and the handler ran: %v", err, ran)
			}
			if got != tt.tenant || (ran && who.Subject != "ada") {
				t.Fatalf("the handler saw tenant %v and subject %q", got, who.Subject)
			}
			if !strings.Contains(logs.String(), tt.logged) {
				t.Fatalf("the log should have %s, got %s", tt.logged, logs)
			}
			// Why a call was refused is ours to know. The caller hears one sentence.
			if err != nil && strings.Contains(err.Error(), "unknown key") {
				t.Fatalf("the caller was told why: %v", err)
			}
		})
	}
}

// A service that calls another one passes its caller's token on. So the tenant
// arrives at the second service exactly as the gateway signed it.
func TestTokenIsPassedOn(t *testing.T) {
	acme := uuid.NewV7()
	var atSecond uuid.UUID
	second, _ := serve(t, func(ctx context.Context) error {
		atSecond, _ = tenant.From(ctx)
		return nil
	})
	first, _ := serve(t, func(ctx context.Context) error {
		next := NewClient(identityv1connect.NewOrganizationServiceClient, second, quiet)
		_, err := next.GetOrganization(ctx, &identityv1.GetOrganizationRequest{})
		return err
	})
	client := NewClient(identityv1connect.NewOrganizationServiceClient, first, quiet)
	_, err := client.GetOrganization(signedBy(t, signer, acme), &identityv1.GetOrganizationRequest{})
	if err != nil || atSecond != acme {
		t.Fatalf("the second service saw tenant %v (err: %v), want %v", atSecond, err, acme)
	}
}

// Keys we can't fetch are our failure, so the caller may try again. A bad token isn't.
func TestRefuse(t *testing.T) {
	req := connect.NewRequest(&identityv1.GetOrganizationRequest{})
	err := refuse(t.Context(), quiet, req.Spec(), fmt.Errorf("%w: connection refused", authn.ErrNoKeys))
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("got %v, want unavailable", err)
	}
}
