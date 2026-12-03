package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/gen/pulse/identity/v1/identityv1connect"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/link"

	"connectrpc.com/connect"
)

// shelf is identity's ExportService with one copy on it, Acme's, that only
// Acme's people can open.
type shelf struct {
	identityv1connect.ExportServiceClient
	id, org string
	sum     string
}

func (s shelf) OpenExport(
	ctx context.Context, req *identityv1.OpenExportRequest,
) (*identityv1.OpenExportResponse, error) {
	who, err := authn.NewVerifier(signer.Keys()).Verify(ctx, authn.Token(ctx))
	if err != nil || req.GetId() != s.id || who.Tenant.String() != s.org {
		return nil, coded(connect.CodeNotFound, "there's no such copy")
	}
	return &identityv1.OpenExportResponse{
		File: "exports/acme/copy.zip", Bytes: 6, Sha256: s.sum, Name: "pulse-acme.zip",
	}, nil
}

func (shelf) RequestExport(
	context.Context, *identityv1.RequestExportRequest,
) (*identityv1.RequestExportResponse, error) {
	return &identityv1.RequestExportResponse{Export: &identityv1.Export{Status: "requested"}}, nil
}

func (shelf) ListExports(
	context.Context, *identityv1.ListExportsRequest,
) (*identityv1.ListExportsResponse, error) {
	return &identityv1.ListExportsResponse{}, nil
}

// A link to a copy works signed in as its organization's owner, until it
// expires, exactly as we made it: never without a session, never for
// another organization, and never with its expiry changed.
func TestDownloadLink(t *testing.T) {
	store, _ := files.NewLocal(t.TempDir())
	if _, err := store.Write(t.Context(), "exports/acme/copy.zip", strings.NewReader("a copy")); err != nil {
		t.Fatal(err)
	}
	key, id := []byte("a key for tests only"), uuid.NewV7()
	session := ada(true)
	sum := sha256.Sum256([]byte("a copy"))
	exports := shelf{id: id.String(), org: session.GetOrganizationId(), sum: hex.EncodeToString(sum[:])}
	api := New(quiet, signer, Clients{Auth: &fakeAuth{session: session}, Exports: exports, Files: store,
		LinkKey: key}, false).Handler()
	address := func(id uuid.UUID, expires time.Time, change func(url.Values)) string {
		u, _ := url.Parse(link.URL("", key, id, expires))
		q := u.Query()
		if change != nil {
			change(q)
		}
		return u.Path + "?" + q.Encode()
	}
	later := time.Now().Add(time.Hour)
	cookie := []string{"Cookie", "pulse_session=adas-token"}
	tests := []struct {
		name    string
		path    string
		headers []string
		want    int
	}{
		{"the owner, signed in", address(id, later, nil), cookie, 200},
		{"nobody signed in", address(id, later, nil), nil, 401},
		{"after it expired", address(id, time.Now().Add(-time.Second), nil), cookie, 410},
		{"with a later expiry written in", address(id, later, func(q url.Values) {
			q.Set("expires", strconv.FormatInt(later.Add(24*time.Hour).Unix(), 10))
		}), cookie, 403},
		{"for a copy that isn't theirs", address(uuid.NewV7(), later, nil), cookie, 404},
	}
	for _, tt := range tests {
		rec := call(api, "GET", tt.path, "", tt.headers...)
		if rec.Code != tt.want {
			t.Errorf("%s: %d %s, want %d", tt.name, rec.Code, rec.Body, tt.want)
		}
	}
	rec := call(api, "GET", address(id, later, nil), "", cookie...)
	h := rec.Header()
	if rec.Body.String() != "a copy" || h.Get("Content-Length") != "6" ||
		h.Get("Repr-Digest") != "sha-256=:"+base64.StdEncoding.EncodeToString(sum[:])+":" {
		t.Fatalf("%q, %v", rec.Body, h)
	}
}
