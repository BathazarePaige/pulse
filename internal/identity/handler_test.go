package identity

import (
	"strings"
	"testing"
	"uuid"

	"connectrpc.com/connect"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
)

func TestCreateOrganization(t *testing.T) {
	const ok = connect.Code(0)
	tests := []struct {
		name, orgName, slug string
		want                connect.Code
	}{
		{"a good one", "Acme Inc", "acme", ok},
		{"dashes inside", "Acme Europe", "acme-eu-2", ok},
		{"the same slug again", "Another Acme", "acme", connect.CodeAlreadyExists},
		{"no name", "   ", "nameless", connect.CodeInvalidArgument},
		{"a name that's too long", strings.Repeat("a", 101), "long-name", connect.CodeInvalidArgument},
		{"a slug that's too short", "Short", "ab", connect.CodeInvalidArgument},
		{"capitals in the slug", "Capitals", "Acme", connect.CodeInvalidArgument},
		{"spaces in the slug", "Spaces", "acme inc", connect.CodeInvalidArgument},
		{"a dash at the end", "Dash", "acme-", connect.CodeInvalidArgument},
		{"two dashes in a row", "Dashes", "acme--eu", connect.CodeInvalidArgument},
	}
	h := NewHandler(NewMemoryStore()) // one store for every case, so the third one collides
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &identityv1.CreateOrganizationRequest{Name: tt.orgName, Slug: tt.slug}
			res, err := h.CreateOrganization(t.Context(), req)
			if tt.want != ok {
				if connect.CodeOf(err) != tt.want {
					t.Fatalf("got %v, want %s", err, tt.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			id, err := uuid.Parse(res.GetOrganization().GetId())
			if err != nil || id[6]>>4 != 7 { // the version is the high half of byte 6
				t.Fatalf("id %q isn't a UUIDv7", res.GetOrganization().GetId())
			}
		})
	}
}

func TestGetOrganization(t *testing.T) {
	h := NewHandler(NewMemoryStore())
	req := &identityv1.CreateOrganizationRequest{Name: "Acme Inc", Slug: "acme"}
	created, err := h.CreateOrganization(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, id string
		want     connect.Code
	}{
		{"the one we made", created.GetOrganization().GetId(), 0},
		{"an ID nobody has", uuid.NewV7().String(), connect.CodeNotFound},
		{"not a UUID", "acme", connect.CodeInvalidArgument},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := h.GetOrganization(t.Context(), &identityv1.GetOrganizationRequest{Id: tt.id})
			if tt.want != 0 {
				if connect.CodeOf(err) != tt.want {
					t.Fatalf("got %v, want %s", err, tt.want)
				}
				return
			}
			if err != nil || res.GetOrganization().GetSlug() != "acme" {
				t.Fatalf("got %v, %v", res, err)
			}
		})
	}
}
