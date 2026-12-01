package authn

import (
	"encoding/base64"
	"net/http/httptest"
	"testing"
)

// What the gateway publishes is what a service reads back.
func TestJWKS(t *testing.T) {
	signer := NewSigner(NewKey())
	rec := httptest.NewRecorder()
	signer.Keys().ServeHTTP(rec, httptest.NewRequest("GET", JWKSPath, nil))

	keys, err := readKeys(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	key, err := keys.Key(t.Context(), signer.kid)
	if err != nil || !key.Equal(public(signer.key)) {
		t.Fatalf("got %x, %v, want the signer's public key", key, err)
	}
	if _, err := readKeys(httptest.NewRecorder().Body); err == nil {
		t.Fatal("an empty document counted as a key set")
	}
}

func TestParseKey(t *testing.T) {
	seed := base64.StdEncoding.EncodeToString(NewKey().Seed())
	key, err := ParseKey(seed)
	if err != nil {
		t.Fatal(err)
	}
	// The same seed is the same key, so a restart in prod keeps the key ID.
	again, _ := ParseKey(seed)
	if NewSigner(key).kid != NewSigner(again).kid {
		t.Fatal("one seed gave two key IDs")
	}
	short := base64.StdEncoding.EncodeToString([]byte("too short"))
	for _, bad := range []string{"", "not base64!", short} {
		if _, err := ParseKey(bad); err == nil {
			t.Fatalf("%q was accepted as a signing key", bad)
		}
	}
}
