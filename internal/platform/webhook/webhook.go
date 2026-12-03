// Package webhook signs and checks webhooks the Standard Webhooks way
// (standardwebhooks.com): what Pulse sends its customers, and what anybody
// receiving them runs to know a request really came from us.
package webhook

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Tolerance is how far a request's timestamp may be from the receiver's clock.
const Tolerance = 5 * time.Minute

var (
	ErrMissing   = errors.New("webhook: the request isn't signed")
	ErrStale     = errors.New("webhook: the timestamp is too far from now")
	ErrSignature = errors.New("webhook: no signature matches")
)

// NewSecret returns a new signing secret: whsec_, then 24 random bytes in base64.
func NewSecret() string {
	key := make([]byte, 24)
	rand.Read(key) // it never fails: it would stop the program first
	return "whsec_" + base64.StdEncoding.EncodeToString(key)
}

// Sign returns the webhook-signature header for one message: a signature for
// every secret, with a space between them.
func Sign(id string, at time.Time, body []byte, secrets ...string) (string, error) {
	var all []string
	for _, secret := range secrets {
		sig, err := sign(secret, id, at.Unix(), body)
		if err != nil {
			return "", err
		}
		all = append(all, sig)
	}
	return strings.Join(all, " "), nil
}

// sign is one signature: an HMAC-SHA256 of the ID, the timestamp and the body,
// with dots between them, keyed with the secret's bytes.
func sign(secret, id string, ts int64, body []byte) (string, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil {
		return "", fmt.Errorf("webhook: the secret isn't base64: %w", err)
	}
	h := hmac.New(sha256.New, key)
	fmt.Fprintf(h, "%s.%d.", id, ts)
	h.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(h.Sum(nil)), nil
}

// Verify checks a request's headers and body against secret, at now.
func Verify(secret string, header http.Header, body []byte, now time.Time) error {
	id := header.Get("webhook-id")
	ts, err := strconv.ParseInt(header.Get("webhook-timestamp"), 10, 64)
	if id == "" || err != nil {
		return ErrMissing
	}
	if age := now.Sub(time.Unix(ts, 0)); age > Tolerance || age < -Tolerance {
		return ErrStale
	}
	want, err := sign(secret, id, ts, body)
	if err != nil {
		return err
	}
	for _, got := range strings.Fields(header.Get("webhook-signature")) {
		if hmac.Equal([]byte(got), []byte(want)) {
			return nil
		}
	}
	return ErrSignature
}
