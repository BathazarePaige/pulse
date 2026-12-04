package authn

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/golang-jwt/jwt/v5"
)

// forge signs a token that looks like one of ours, with any method and any key,
// after change has had its way with the payload.
func forge(t *testing.T, method jwt.SigningMethod, key any, kid string, change func(*payload)) string {
	t.Helper()
	now := time.Now()
	p := payload{RegisteredClaims: jwt.RegisteredClaims{
		Issuer:    Gateway,
		Audience:  jwt.ClaimStrings{audience},
		Subject:   "eve",
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(TTL)),
	}}
	if change != nil {
		change(&p)
	}
	token := jwt.NewWithClaims(method, p)
	token.Header["kid"] = kid
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

func TestVerify(t *testing.T) {
	key, theirs := NewKey(), NewKey()
	signer := NewSigner(key)
	verifier := NewVerifier(signer.Keys())
	said := Claims{Tenant: uuid.NewV7(), Subject: "ada", Permissions: []string{"members:read"}}
	good, err := signer.Sign(said)
	if err != nil {
		t.Fatal(err)
	}

	// The good token, with the payload of another one: a different tenant, the old signature.
	other, _ := signer.Sign(Claims{Tenant: uuid.NewV7(), Subject: "ada"})
	ours, swap := strings.Split(good, "."), strings.Split(other, ".")
	edited := strings.Join([]string{ours[0], swap[1], ours[2]}, ".")

	late := NewSigner(key)
	late.now = func() time.Time { return time.Now().Add(-2 * time.Minute) }
	expired, _ := late.Sign(said)

	// The classic: the token picks the algorithm. HMAC with our public key as the
	// secret, and none, which is no signature at all.
	ed, kid := jwt.SigningMethodEdDSA, signer.kid
	withHMAC := forge(t, jwt.SigningMethodHS256, []byte(public(key)), kid, nil)
	unsigned := forge(t, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, kid, nil)

	tests := []struct {
		name  string
		token string
		want  error // nil means the token is good
	}{
		{"a token the gateway signed", good, nil},
		{"the payload edited afterwards", edited, jwt.ErrTokenSignatureInvalid},
		{"expired two minutes ago", expired, jwt.ErrTokenExpired},
		{"a key of their own", forge(t, ed, theirs, KeyID(public(theirs)), nil), ErrUnknownKey},
		{"their key, under our key ID", forge(t, ed, theirs, kid, nil), jwt.ErrTokenSignatureInvalid},
		{"for another audience", forge(t, ed, key, kid, func(p *payload) {
			p.Audience = jwt.ClaimStrings{"somebody-else"}
		}), jwt.ErrTokenInvalidAudience},
		{"from another issuer", forge(t, ed, key, kid, func(p *payload) {
			p.Issuer = "somebody-else"
		}), ErrNotBelieved},
		{"with no expiry", forge(t, ed, key, kid, func(p *payload) {
			p.ExpiresAt = nil
		}), jwt.ErrTokenRequiredClaimMissing},
		{"HMAC, with our public key as the secret", withHMAC, jwt.ErrTokenSignatureInvalid},
		{"no signature at all", unsigned, jwt.ErrTokenSignatureInvalid},
		{"not a token", "let me in", jwt.ErrTokenMalformed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := verifier.Verify(t.Context(), tt.token)
			if !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
			if tt.want != nil {
				return
			}
			if got.Tenant != said.Tenant || got.Subject != "ada" ||
				!slices.Equal(got.Permissions, said.Permissions) {
				t.Fatalf("the token said %+v, and we read %+v", said, got)
			}
		})
	}
}

// Who may grant what: each kind of permission from each issuer, and the mix.
func TestWhoMayGrantWhat(t *testing.T) {
	gateway, admin := NewSigner(NewKey()), NewStaffSigner(NewKey())
	verifier := NewVerifier(gateway.Keys()).WithStaff(admin.Keys())
	org, staff := uuid.NewV7(), StaffSubject+uuid.NewV7().String()
	read, flags := []string{"monitors:read"}, []string{"flags:write"}
	tests := []struct {
		name   string
		signer *Signer
		claims Claims
		ok     bool
	}{
		{"a customer's permission, from the gateway", gateway,
			Claims{Tenant: org, Subject: "ada", Permissions: read}, true},
		{"a staff permission, from the gateway", gateway,
			Claims{Subject: "ops", Permissions: flags}, false},
		{"an access, from the gateway", gateway,
			Claims{Tenant: org, Subject: "ada", Permissions: read, Acting: "a1"}, false},
		{"a staff permission, from admin", admin,
			Claims{Subject: staff, Permissions: flags}, true},
		{"a staff permission for one organization, from admin", admin,
			Claims{Tenant: org, Subject: staff, Permissions: []string{"entitlements:override"}}, true},
		{"a customer's permission, from admin", admin,
			Claims{Tenant: org, Subject: staff, Permissions: read}, false},
		{"a customer's permission inside an access, from admin", admin,
			Claims{Tenant: org, Subject: staff, Permissions: read, Acting: "a1"}, true},
		{"an access with no organization", admin,
			Claims{Subject: staff, Permissions: read, Acting: "a1"}, false},
		{"both kinds at once", admin,
			Claims{Tenant: org, Subject: staff, Permissions: append(read, flags...), Acting: "a1"}, false},
		{"from admin, for somebody who isn't staff", admin,
			Claims{Subject: "ada", Permissions: flags}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			token, err := tt.signer.Sign(tt.claims)
			if err != nil {
				t.Fatal(err)
			}
			got, err := verifier.Verify(t.Context(), token)
			switch {
			case tt.ok && err != nil:
				t.Fatalf("refused: %v", err)
			case !tt.ok && !errors.Is(err, ErrNotBelieved):
				t.Fatalf("got %v, want it refused as not believed", err)
			case tt.ok && got.Staff != (tt.signer == admin):
				t.Fatalf("staff is %v, from %s", got.Staff, tt.signer.issuer)
			}
		})
	}
	// A service that doesn't trust admin's keys yet refuses every staff token.
	token, _ := admin.Sign(Claims{Subject: staff, Permissions: flags})
	if _, err := NewVerifier(gateway.Keys()).Verify(t.Context(), token); !errors.Is(err, ErrNotBelieved) {
		t.Fatalf("got %v from a verifier that only trusts the gateway", err)
	}
}
