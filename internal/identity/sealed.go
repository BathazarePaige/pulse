package identity

import (
	"uuid"

	"github.com/dev-marker/pulse/internal/platform/crypt"
)

// clientSecretOf is where an organization's single sign-on client secret is
// sealed: with the organization's own data key.
func clientSecretOf(org uuid.UUID) crypt.Field {
	return crypt.Field{Tenant: org, Table: "sso_connections", Column: "client_secret", Row: org.String()}
}

// totpSecretOf is where a person's second factor is sealed. It's theirs, not
// any organization's, so the key is Pulse's own.
func totpSecretOf(user uuid.UUID) crypt.Field {
	return crypt.Field{Tenant: crypt.Platform, Table: "totp_secrets", Column: "secret", Row: user.String()}
}
