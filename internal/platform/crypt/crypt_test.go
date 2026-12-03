package crypt

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"uuid"
)

// field is one place in one tenant's rows.
func field(tenant uuid.UUID, row string) Field {
	return Field{Tenant: tenant, Table: "webhook_endpoints", Column: "secret", Row: row}
}

func newKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, 32)
	rand.Read(key)
	return key
}

func TestSealOpens(t *testing.T) {
	key, f := newKey(t), field(uuid.New(), "1")
	sealed, err := seal(key, 3, f, []byte("whsec_one"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sealed, "s1:3:") || strings.Contains(sealed, "whsec") {
		t.Fatalf("sealed as %q", sealed)
	}
	version, body, err := parse(sealed)
	if err != nil || version != 3 {
		t.Fatalf("parse: version %d, %v", version, err)
	}
	plain, err := open(key, body, f)
	if err != nil || string(plain) != "whsec_one" {
		t.Fatalf("open: %q, %v", plain, err)
	}
}

// Every byte of a sealed value is checked: change one, and it doesn't open.
func TestAChangedByteDoesNotOpen(t *testing.T) {
	key, f := newKey(t), field(uuid.New(), "1")
	sealed, _ := seal(key, 1, f, []byte("whsec_one"))
	_, body, _ := parse(sealed)
	for i := range body {
		changed := bytes.Clone(body)
		changed[i] ^= 1
		if _, err := open(key, changed, f); !errors.Is(err, ErrSealed) {
			t.Fatalf("byte %d changed, and it opened", i)
		}
	}
}

// The attack people forget: a sealed value copied to another place. The
// ciphertext is perfect, and it still mustn't open anywhere but where it was
// written.
func TestACopyDoesNotOpenElsewhere(t *testing.T) {
	key, acme, globex := newKey(t), uuid.New(), uuid.New()
	sealed, _ := seal(key, 1, field(acme, "1"), []byte("whsec_one"))
	_, body, _ := parse(sealed)
	elsewhere := map[string]Field{
		"another row":    field(acme, "2"),
		"another tenant": field(globex, "1"),
		"another column": {Tenant: acme, Table: "webhook_endpoints", Column: "old_secret", Row: "1"},
		"another table":  {Tenant: acme, Table: "sso_connections", Column: "secret", Row: "1"},
	}
	for name, f := range elsewhere {
		if _, err := open(key, body, f); !errors.Is(err, ErrSealed) {
			t.Errorf("copied to %s, and it opened", name)
		}
	}
}

// A nonce is never used twice with the same key: GCM's one rule.
func TestNoNonceTwice(t *testing.T) {
	key, f := newKey(t), field(uuid.New(), "1")
	seen := map[string]bool{}
	for range 100_000 {
		sealed, _ := seal(key, 1, f, []byte("whsec_one"))
		_, body, _ := parse(sealed)
		nonce := string(body[:12])
		if seen[nonce] {
			t.Fatal("a nonce came round twice")
		}
		seen[nonce] = true
	}
}

// The stored format says its own version and its key's, and nothing else
// passes for it.
func TestFormat(t *testing.T) {
	body := base64.RawStdEncoding.EncodeToString([]byte("not really"))
	wrong := []string{"whsec_plain", "s2:1:" + body, "s1:x:" + body, "s1:0:" + body, "s1:1:%%%", "s1:1"}
	for _, v := range wrong {
		if _, _, err := parse(v); !errors.Is(err, ErrSealed) {
			t.Errorf("%q parsed", v)
		}
	}
	if !IsSealed("s1:1:"+body) || IsSealed("whsec_plain") {
		t.Error("IsSealed")
	}
	if Prefix(7) != "s1:7:" {
		t.Errorf("Prefix(7) = %q", Prefix(7))
	}
}
