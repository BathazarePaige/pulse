package pay_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"testing"
	"time"
	"uuid"

	"github.com/dev-marker/pulse/internal/billing/pay"
)

// sign is what payfake does to every delivery.
func sign(secret string, at time.Time, body []byte) string {
	t := fmt.Sprint(at.Unix())
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(t + "."))
	mac.Write(body)
	return "t=" + t + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

// Only a delivery signed with our secret, over exactly these bytes, a moment
// ago, is an event.
func TestVerifyPayfake(t *testing.T) {
	const secret = "whsec_test"
	now := time.Now()
	body := fmt.Appendf(nil, `{"id":"evt_1","type":"charge.failed","charge":{"id":"ch_1",`+
		`"amount":2900,"currency":"USD","status":"failed","metadata":{"tenant":%q,"invoice":%q}}}`,
		uuid.NewV7(), uuid.NewV7())
	edited := bytes.Replace(body, []byte(`"status":"failed"`), []byte(`"status":"succeeded"`), 1)
	tests := []struct {
		name   string
		header string
		body   []byte
		want   error
	}{
		{"as it was sent", sign(secret, now, body), body, nil},
		{"a body edited after signing", sign(secret, now, body), edited, pay.ErrSignature},
		{"a delivery from an hour ago", sign(secret, now.Add(-time.Hour), body), body, pay.ErrStale},
		{"signed with another secret", sign("whsec_guess", now, body), body, pay.ErrSignature},
		{"no signature at all", "", body, pay.ErrSignature},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, err := pay.VerifyPayfake(secret, tt.header, tt.body, now)
			if !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
			if err == nil && (e.ID != "evt_1" || e.Payment.Status != pay.Failed) {
				t.Fatalf("got %+v", e)
			}
		})
	}
}
