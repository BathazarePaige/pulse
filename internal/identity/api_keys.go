package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/authz"
)

// A key looks like pulse_k3j9x7m2q4ab_ZT5SSGKCLDE4T4NWOI7LUSB6XA. The start says
// what it is, to a person and to a secret scanner. The twelve letters after it
// are its prefix's own: we find the key by them, and show them in lists. The
// rest is the secret, 26 characters from crypto/rand, which we never keep.
const (
	keyStart  = "pulse_"
	idLen     = 12
	secretLen = 26
)

// newKey returns a new key's prefix, and its secret.
func newKey() (prefix, secret string) {
	return keyStart + strings.ToLower(rand.Text()[:idLen]), rand.Text()
}

// splitKey takes a key apart into its prefix and its secret.
func splitKey(key string) (prefix, secret string, ok bool) {
	rest, ok := strings.CutPrefix(key, keyStart)
	id, secret, ok2 := strings.Cut(rest, "_")
	if !ok || !ok2 || len(id) != idLen || len(secret) != secretLen {
		return "", "", false
	}
	return keyStart + id, secret, true
}

// hashSecret is what we keep of a secret. SHA-256 is enough, because nobody
// chose it: 130 random bits can't be guessed, however fast the hash is.
func hashSecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// What the key calls can say went wrong.
var (
	ErrNoKey = errors.New("no such API key")
)

// The overlap a rotation gives the old secret when the caller doesn't say,
// and the longest it can be.
const (
	defaultOverlap = 24 * time.Hour
	maxOverlap     = 7 * 24 * time.Hour
)

// APIKeyHandler serves APIKeyService, the contract in api_keys.proto.
type APIKeyHandler struct {
	store *PostgresStore
}

// NewAPIKeyHandler returns an APIKeyHandler that keeps its keys in store.
func NewAPIKeyHandler(store *PostgresStore) *APIKeyHandler {
	return &APIKeyHandler{store: store}
}

// CreateAPIKey makes a key for the caller's organization. The answer is the
// only place its secret ever appears.
func (h *APIKeyHandler) CreateAPIKey(
	ctx context.Context, req *identityv1.CreateAPIKeyRequest,
) (*identityv1.CreateAPIKeyResponse, error) {
	who, _ := authn.From(ctx)
	maker, err := uuid.Parse(who.Subject)
	if err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("a key is made by a person"))
	}
	name := strings.TrimSpace(req.GetName())
	if n := utf8.RuneCountInString(name); n < 1 || n > 100 {
		return nil, invalid("name must be 1 to 100 characters")
	}
	scopes := slices.Compact(slices.Sorted(slices.Values(req.GetScopes())))
	if len(scopes) == 0 {
		return nil, invalid("scopes must name at least one permission")
	}
	for _, s := range scopes {
		if !slices.Contains(authz.Keys, s) {
			keys := strings.Join(authz.Keys, " or ")
			return nil, invalid(fmt.Sprintf("a key can't have %s, only %s", s, keys))
		}
	}
	// Nobody makes a key that can do more than they can.
	if !authz.Covers(who.Permissions, scopes) {
		err := errors.New("a key can't have a permission you don't have")
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}
	var expires *time.Time
	if req.GetExpiresAt() != nil {
		at := req.GetExpiresAt().AsTime()
		if !at.After(time.Now()) {
			return nil, invalid("expires_at must be in the future")
		}
		expires = &at
	}
	prefix, secret := newKey()
	key, err := h.store.CreateAPIKey(ctx, Key{
		Name: name, Prefix: prefix, Scopes: scopes, CreatedBy: maker, ExpiresAt: expires,
	}, hashSecret(secret))
	if err != nil {
		return nil, coded(err)
	}
	return &identityv1.CreateAPIKeyResponse{Key: key.proto(), Secret: prefix + "_" + secret}, nil
}

// ListAPIKeys returns the organization's keys, newest first. Never a secret.
func (h *APIKeyHandler) ListAPIKeys(
	ctx context.Context, _ *identityv1.ListAPIKeysRequest,
) (*identityv1.ListAPIKeysResponse, error) {
	keys, err := h.store.ListAPIKeys(ctx)
	if err != nil {
		return nil, coded(err)
	}
	res := &identityv1.ListAPIKeysResponse{}
	for _, k := range keys {
		res.Keys = append(res.Keys, k.proto())
	}
	return res, nil
}

// RotateAPIKey gives a key a new secret, and the old one an overlap.
func (h *APIKeyHandler) RotateAPIKey(
	ctx context.Context, req *identityv1.RotateAPIKeyRequest,
) (*identityv1.RotateAPIKeyResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, invalid("id must be a UUID")
	}
	overlap := defaultOverlap
	if req.OverlapSeconds != nil {
		overlap = time.Duration(req.GetOverlapSeconds()) * time.Second
	}
	if overlap < 0 || overlap > maxOverlap {
		return nil, invalid("overlap_seconds must be between 0 and 604800")
	}
	_, secret := newKey()
	key, err := h.store.RotateAPIKey(ctx, id, hashSecret(secret), overlap)
	if err != nil {
		return nil, coded(err)
	}
	return &identityv1.RotateAPIKeyResponse{Key: key.proto(), Secret: key.Prefix + "_" + secret}, nil
}

// RevokeAPIKey stops a key. Revoking one twice is no error.
func (h *APIKeyHandler) RevokeAPIKey(
	ctx context.Context, req *identityv1.RevokeAPIKeyRequest,
) (*identityv1.RevokeAPIKeyResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, invalid("id must be a UUID")
	}
	key, err := h.store.RevokeAPIKey(ctx, id)
	if err != nil {
		return nil, coded(err)
	}
	return &identityv1.RevokeAPIKeyResponse{Key: key.proto()}, nil
}

// LookupAPIKey says whose a key is, and what it may do. A key that isn't
// well formed, isn't ours, has the wrong secret, is revoked or has expired all
// get the same answer, so a guess learns nothing.
func (h *APIKeyHandler) LookupAPIKey(
	ctx context.Context, req *identityv1.LookupAPIKeyRequest,
) (*identityv1.LookupAPIKeyResponse, error) {
	prefix, secret, ok := splitKey(req.GetKey())
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, ErrNoKey)
	}
	key, err := h.store.APIKey(ctx, prefix, hashSecret(secret), time.Now())
	// A key works for an organization that's active, or suspended and paying
	// its way back. Being set up, closed or gone, it's no key at all.
	if err == nil && key.State != Active && key.State != Suspended {
		err = ErrNoKey
	}
	if errors.Is(err, ErrNoKey) {
		return nil, connect.NewError(connect.CodeNotFound, ErrNoKey)
	}
	if err != nil {
		return nil, err
	}
	return &identityv1.LookupAPIKeyResponse{
		OrganizationId: key.Tenant.String(), Prefix: key.Prefix, Scopes: key.Scopes,
		Suspended: key.State == Suspended, Name: key.Name,
	}, nil
}

// proto is a key the way the contract says it, without its secret.
func (k Key) proto() *identityv1.APIKey {
	ts := func(t *time.Time) *timestamppb.Timestamp {
		if t == nil {
			return nil
		}
		return timestamppb.New(*t)
	}
	return &identityv1.APIKey{
		Id: k.ID.String(), Name: k.Name, Prefix: k.Prefix, Scopes: k.Scopes, CreatedBy: k.CreatedBy.String(),
		CreatedAt: timestamppb.New(k.CreatedAt), LastUsedAt: ts(k.LastUsedAt), ExpiresAt: ts(k.ExpiresAt),
		RevokedAt: ts(k.RevokedAt), OldSecretUntil: ts(k.OldUntil),
	}
}
