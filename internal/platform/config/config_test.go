package config

import (
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	prod := map[string]string{"PULSE_ENV": "prod", "DATABASE_URL": "postgres://db/identity"}
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string // "" means no error
	}{
		{"laptop defaults", nil, ""},
		{"prod with a url", prod, ""},
		{"prod without a url", map[string]string{"PULSE_ENV": "prod"}, "required in prod"},
		{"unknown env", map[string]string{"PULSE_ENV": "staging"}, "PULSE_ENV"},
		{"bad log level", map[string]string{"LOG_LEVEL": "loud"}, "LOG_LEVEL"},
		{"bad timeout", map[string]string{"SHUTDOWN_TIMEOUT": "soon"}, "SHUTDOWN_TIMEOUT"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := Load("identity", ":8081", func(k string) string { return tt.env[k] }, Database)
			if tt.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("got %v, want an error about %s", err, tt.wantErr)
			}
			if err == nil && (c.HTTPAddr != ":8081" || !strings.HasSuffix(c.DatabaseURL, "/identity")) {
				t.Fatalf("wrong address or database: %+v", c)
			}
		})
	}
}

// A service is only asked for what it needs. The gateway has no database, but it must find identity.
func TestLoadNeeds(t *testing.T) {
	prod := func(k string) string { return map[string]string{"PULSE_ENV": "prod"}[k] }
	if _, err := Load("gateway", ":8080", prod); err != nil {
		t.Fatalf("with no needs, got %v", err)
	}
	_, err := Load("gateway", ":8080", prod, Identity)
	if err == nil || !strings.Contains(err.Error(), "IDENTITY_URL") {
		t.Fatalf("got %v, want an error about IDENTITY_URL", err)
	}
	// The gateway signs internal tokens, and every service checks them.
	_, err = Load("gateway", ":8080", prod, Signing)
	if err == nil || !strings.Contains(err.Error(), "TOKEN_SIGNING_KEY") {
		t.Fatalf("got %v, want an error about TOKEN_SIGNING_KEY", err)
	}
	_, err = Load("identity", ":8081", prod, JWKS)
	if err == nil || !strings.Contains(err.Error(), "JWKS_URL") {
		t.Fatalf("got %v, want an error about JWKS_URL", err)
	}
	// identity counts logins in Redis, and sends email.
	_, err = Load("identity", ":8081", prod, Redis, Mail)
	for _, name := range []string{"REDIS_URL", "SMTP_ADDR"} {
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("got %v, want an error about %s", err, name)
		}
	}
}

// On a laptop, the service and its migrations log in as two different roles.
func TestDevRoles(t *testing.T) {
	c, err := Load("identity", ":8081", func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.DatabaseURL, "//identity_app:") {
		t.Fatalf("the service logs in with %s", c.DatabaseURL)
	}
	if !strings.Contains(c.MigrateURL, "//identity_owner:") {
		t.Fatalf("the migrations log in with %s", c.MigrateURL)
	}
}
