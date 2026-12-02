package pay

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Tolerance is how far a webhook's timestamp may be from our clock. A signed
// request that's older than that is somebody replaying it.
const Tolerance = 5 * time.Minute

var (
	ErrSignature = errors.New("the signature doesn't match")
	ErrStale     = errors.New("the signature is too old")
)

// VerifyPayfake checks a webhook from payfake and returns its event. The header
// is "t=<unix time>,v1=<hex>": an HMAC-SHA256, with the secret we share, of the
// time, a dot, and the body exactly as it arrived.
func VerifyPayfake(secret, header string, body []byte, now time.Time) (Event, error) {
	var t, v1 string
	for part := range strings.SplitSeq(header, ",") {
		key, value, _ := strings.Cut(part, "=")
		switch key {
		case "t":
			t = value
		case "v1":
			v1 = value
		}
	}
	sent, err := strconv.ParseInt(t, 10, 64)
	if err != nil {
		return Event{}, ErrSignature
	}
	got, err := hex.DecodeString(v1)
	if err != nil {
		return Event{}, ErrSignature
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(t + "."))
	mac.Write(body)
	if !hmac.Equal(got, mac.Sum(nil)) {
		return Event{}, ErrSignature
	}
	if age := now.Sub(time.Unix(sent, 0)); age > Tolerance || age < -Tolerance {
		return Event{}, ErrStale
	}
	return decode(body)
}
