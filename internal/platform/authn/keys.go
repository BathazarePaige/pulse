package authn

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// ErrUnknownKey means a token names a key that the gateway doesn't publish.
var ErrUnknownKey = errors.New("authn: unknown key")

// NewKey returns a new random signing key.
func NewKey() ed25519.PrivateKey {
	_, key, _ := ed25519.GenerateKey(nil) // crypto/rand never fails
	return key
}

// ParseKey reads a signing key from configuration: 32 random bytes in base64,
// which is what openssl rand -base64 32 prints.
func ParseKey(encoded string) (ed25519.PrivateKey, error) {
	seed, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("authn: a signing key is 32 bytes in base64")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// public returns the half of key that's safe to publish.
func public(key ed25519.PrivateKey) ed25519.PublicKey {
	return key.Public().(ed25519.PublicKey)
}

// KeyID names a public key by its fingerprint: the start of its SHA-256, in hex.
func KeyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

// Keys is a set of public keys, by key ID.
type Keys map[string]ed25519.PublicKey

// Key returns the key with this ID, or ErrUnknownKey.
func (k Keys) Key(_ context.Context, kid string) (ed25519.PublicKey, error) {
	if key, ok := k[kid]; ok {
		return key, nil
	}
	return nil, ErrUnknownKey
}

// JWKSPath is where the gateway publishes its public keys.
const JWKSPath = "/.well-known/jwks.json"

// jwks is a JSON Web Key Set, the standard document for publishing public keys.
type jwks struct {
	Keys []jwk `json:"keys"`
}

// jwk is one Ed25519 public key, the way RFC 8037 writes it.
type jwk struct {
	Kty string `json:"kty"` // the key type: OKP
	Crv string `json:"crv"` // the curve: Ed25519
	Kid string `json:"kid"`
	X   string `json:"x"` // the public key itself, in base64url
}

// ServeHTTP publishes the keys as a JWKS document.
func (k Keys) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var doc jwks
	for kid, key := range k {
		x := base64.RawURLEncoding.EncodeToString(key)
		doc.Keys = append(doc.Keys, jwk{Kty: "OKP", Crv: "Ed25519", Kid: kid, X: x})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(doc)
}

// readKeys reads a JWKS document, and keeps the Ed25519 keys in it.
func readKeys(r io.Reader) (Keys, error) {
	var doc jwks
	if err := json.NewDecoder(io.LimitReader(r, 1<<20)).Decode(&doc); err != nil {
		return nil, fmt.Errorf("jwks: %w", err)
	}
	keys := Keys{}
	for _, k := range doc.Keys {
		x, err := base64.RawURLEncoding.DecodeString(k.X)
		if k.Kty != "OKP" || k.Crv != "Ed25519" || err != nil || len(x) != ed25519.PublicKeySize {
			continue
		}
		keys[k.Kid] = x
	}
	if len(keys) == 0 {
		return nil, errors.New("jwks: no Ed25519 keys in the document")
	}
	return keys, nil
}
