// Package link signs the address of a download, so nobody can change it, or
// make one up, and it stops working when it says it does.
package link

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"
	"uuid"
)

// What a link that doesn't work is.
var (
	ErrSignature = errors.New("this link isn't one we made")
	ErrExpired   = errors.New("this link has expired")
)

// Sign is the signature of a link to the export id that works until
// expires. The expiry is inside what's signed, so nobody can write in a later one.
func Sign(key []byte, id uuid.UUID, expires time.Time) string {
	h := hmac.New(sha256.New, key)
	fmt.Fprintf(h, "pulse export link v1\n%s\n%d\n", id, expires.Unix())
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

// Check says whether a signature is ours, for this export and this expiry,
// and whether the link still works at now.
func Check(key []byte, id uuid.UUID, expires time.Time, signature string, now time.Time) error {
	got, err := base64.RawURLEncoding.DecodeString(signature)
	want, _ := base64.RawURLEncoding.DecodeString(Sign(key, id, expires))
	if err != nil || !hmac.Equal(got, want) {
		return ErrSignature
	}
	if !now.Before(expires) {
		return ErrExpired
	}
	return nil
}

// URL is the whole link: where the gateway is, the export, and the two
// values that prove we made it.
func URL(base string, key []byte, id uuid.UUID, expires time.Time) string {
	q := url.Values{}
	q.Set("expires", strconv.FormatInt(expires.Unix(), 10))
	q.Set("signature", Sign(key, id, expires))
	return base + "/v1/exports/" + id.String() + "/download?" + q.Encode()
}
