package monitor

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
)

func TestValid(t *testing.T) {
	ok := Settings{Name: "Acme's shop", URL: "https://shop.acme.test/health"}
	with := func(change func(*Settings)) Settings {
		s := ok
		change(&s)
		return s
	}
	tests := []struct {
		name string
		in   Settings
		ok   bool
	}{
		{"a name and an address", ok, true},
		{"plain http", with(func(s *Settings) { s.URL = "http://shop.acme.test" }), true},
		{"another port", with(func(s *Settings) { s.URL = "https://shop.acme.test:8443/" }), true},
		{"no name", with(func(s *Settings) { s.Name = "  " }), false},
		{"a name of 101 characters", with(func(s *Settings) { s.Name = strings.Repeat("é", 101) }), false},
		{"no address", with(func(s *Settings) { s.URL = "" }), false},
		{"no scheme", with(func(s *Settings) { s.URL = "shop.acme.test/health" }), false},
		{"a file", with(func(s *Settings) { s.URL = "file:///etc/passwd" }), false},
		{"another protocol", with(func(s *Settings) { s.URL = "gopher://shop.acme.test" }), false},
		{"no host", with(func(s *Settings) { s.URL = "https:///health" }), false},
		{"a password in it", with(func(s *Settings) { s.URL = "https://ada:secret@shop.acme.test" }), false},
		{"an address of 3000 characters", with(func(s *Settings) { s.URL += strings.Repeat("a", 3000) }), false},
		{"every 10 seconds", with(func(s *Settings) { s.Interval = 10 * time.Second }), false},
		{"once a week", with(func(s *Settings) { s.Interval = 7 * 24 * time.Hour }), false},
		{"a minute to answer", with(func(s *Settings) { s.Timeout = time.Minute }), false},
		{"a status that doesn't exist", with(func(s *Settings) { s.ExpectedStatus = 99 }), false},
		{"a 401 is what we want", with(func(s *Settings) { s.ExpectedStatus = 401 }), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := valid(tt.in)
			if (err == nil) != tt.ok || (err != nil && connect.CodeOf(err) != connect.CodeInvalidArgument) {
				t.Fatalf("got %v, want ok to be %v", err, tt.ok)
			}
		})
	}

	// What's stored is tidy: defaults filled in, and no fragment on the address.
	got, err := valid(Settings{Name: " Acme's shop ", URL: "https://shop.acme.test/health#top"})
	want := Settings{
		Name: "Acme's shop", URL: "https://shop.acme.test/health",
		Interval: DefaultInterval, Timeout: DefaultTimeout,
	}
	if err != nil || got != want {
		t.Fatalf("got %+v, %v, want %+v", got, err, want)
	}
}
