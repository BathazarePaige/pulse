package link

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
	"uuid"
)

// A link works until it expires, and only exactly as we made it.
func TestLink(t *testing.T) {
	key, other := []byte("a key for tests only"), []byte("somebody else's key")
	id, expires := uuid.NewV7(), time.Now().Add(time.Hour).Truncate(time.Second)
	good := Sign(key, id, expires)
	now := time.Now()
	cases := []struct {
		name      string
		id        uuid.UUID
		expires   time.Time
		signature string
		key       []byte
		now       time.Time
		want      error
	}{
		{"as we made it", id, expires, good, key, now, nil},
		{"after it expires", id, expires, good, key, expires, ErrExpired},
		{"with a later expiry written in", id, expires.Add(time.Hour), good, key, now, ErrSignature},
		{"for another export", uuid.NewV7(), expires, good, key, now, ErrSignature},
		{"checked with another key", id, expires, good, other, now, ErrSignature},
		{"with a signature made up", id, expires, "bm90IG91cnM", key, now, ErrSignature},
		{"with no signature", id, expires, "", key, now, ErrSignature},
	}
	for _, c := range cases {
		if err := Check(c.key, c.id, c.expires, c.signature, c.now); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}

// The whole link carries the export, the expiry and the signature, and
// nothing else: no organization, and nobody's name.
func TestURL(t *testing.T) {
	key, id, expires := []byte("a key for tests only"), uuid.NewV7(), time.Unix(1798329600, 0)
	u, err := url.Parse(URL("http://localhost:8080", key, id, expires))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(u.Path, "/v1/exports/"+id.String()+"/download") {
		t.Errorf("path %s", u.Path)
	}
	q := u.Query()
	if q.Get("expires") != "1798329600" || q.Get("signature") != Sign(key, id, expires) || len(q) != 2 {
		t.Errorf("query %v", q)
	}
}
