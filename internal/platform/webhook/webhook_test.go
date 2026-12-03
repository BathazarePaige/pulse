package webhook

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The example everyone who speaks Standard Webhooks tests against: this
// secret, ID, time and body sign to exactly this.
const (
	secret = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"
	id     = "msg_p5jXN8AQM9LWM0D4loKWxJek"
	body   = `{"test": 2432232314}`
	want   = "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="
)

var at = time.Unix(1614265330, 0)

func headers(id string, ts time.Time, signature string) http.Header {
	h := http.Header{}
	h.Set("webhook-id", id)
	h.Set("webhook-timestamp", strconv.FormatInt(ts.Unix(), 10))
	h.Set("webhook-signature", signature)
	return h
}

func TestTheSpecificationsExample(t *testing.T) {
	got, err := Sign(id, at, []byte(body), secret)
	if err != nil || got != want {
		t.Fatalf("got %q, %v, want %q", got, err, want)
	}
	if err := Verify(secret, headers(id, at, got), []byte(body), at); err != nil {
		t.Fatal(err)
	}
}

// Change any one of the three things that are signed, and it's refused.
func TestTamperingIsRefused(t *testing.T) {
	cases := map[string]struct {
		id   string
		ts   time.Time
		body string
	}{
		"body": {id, at, `{"test": 2432232315}`},
		"id":   {"msg_somebody_elses", at, body},
		"time": {id, at.Add(time.Second), body},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := Verify(secret, headers(c.id, c.ts, want), []byte(c.body), at)
			if !errors.Is(err, ErrSignature) {
				t.Fatalf("got %v, want ErrSignature", err)
			}
		})
	}
}

// A request recorded and played back later is refused, however good its
// signature: the timestamp is inside it, and too old.
func TestAnOldRequestIsRefused(t *testing.T) {
	later := at.Add(Tolerance + time.Second)
	if err := Verify(secret, headers(id, at, want), []byte(body), later); !errors.Is(err, ErrStale) {
		t.Fatalf("got %v, want ErrStale", err)
	}
	if err := Verify(secret, http.Header{}, []byte(body), at); !errors.Is(err, ErrMissing) {
		t.Fatalf("got %v, want ErrMissing", err)
	}
}

// While a secret is rotated, a request carries a signature for each, and a
// receiver holding either one accepts it.
func TestTwoSignaturesDuringRotation(t *testing.T) {
	next := NewSecret()
	both, err := Sign(id, at, []byte(body), next, secret)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(strings.Fields(both)); n != 2 {
		t.Fatalf("got %d signatures, want 2: %s", n, both)
	}
	for _, s := range []string{secret, next} {
		if err := Verify(s, headers(id, at, both), []byte(body), at); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if err := Verify(NewSecret(), headers(id, at, both), []byte(body), at); !errors.Is(err, ErrSignature) {
		t.Fatalf("got %v, want a third secret refused", err)
	}
}
