// Package monitor is Pulse's product: the addresses an organization asked us
// to watch, and what we found when we looked.
package monitor

import (
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"
)

// A Monitor is one address, and how an organization wants it watched.
type Monitor struct {
	ID uuid.UUID
	Settings
	Paused    bool
	Status    string     // what the latest check found: StatusUp, StatusDown or StatusUnknown
	CheckedAt *time.Time // when that check started
	CreatedAt time.Time
}

// What a monitor can be.
const (
	StatusUnknown = "unknown" // never checked
	StatusUp      = "up"
	StatusDown    = "down"
)

// Settings is the part of a monitor that its owner chooses.
type Settings struct {
	Name           string
	URL            string
	Interval       time.Duration // how often we look
	Timeout        time.Duration // how long one look may take
	ExpectedStatus int           // the status code that counts as up; 0 means any 2xx
}

// The bounds of a monitor's settings.
const (
	DefaultInterval = time.Minute
	MinInterval     = 30 * time.Second
	MaxInterval     = 24 * time.Hour
	DefaultTimeout  = 10 * time.Second
	MinTimeout      = time.Second
	MaxTimeout      = 20 * time.Second
	maxURL          = 2048
)

// What the store can say went wrong.
var (
	ErrNotFound = errors.New("no such monitor")
	ErrRecorded = errors.New("this turn has a result already")
	ErrLimit    = errors.New("as many monitors as the plan allows")
)

// valid checks the settings somebody sent, fills in the defaults, and returns
// them the way we store them.
func valid(s Settings) (Settings, error) {
	s.Name = strings.TrimSpace(s.Name)
	if n := utf8.RuneCountInString(s.Name); n < 1 || n > 100 {
		return s, invalid("name must be 1 to 100 characters")
	}
	if len(s.URL) > maxURL {
		return s, invalid("url is too long")
	}
	u, err := url.Parse(s.URL)
	switch {
	case err != nil || u.Hostname() == "":
		return s, invalid("url must be an address like https://example.com/health")
	case u.Scheme != "http" && u.Scheme != "https":
		return s, invalid("url must start with http:// or https://")
	case u.User != nil:
		// A password in a URL would sit in our database, and in every log.
		return s, invalid("url must not carry a user name or a password")
	}
	u.Fragment = ""
	s.URL = u.String()

	if s.Interval == 0 {
		s.Interval = DefaultInterval
	}
	if s.Timeout == 0 {
		s.Timeout = DefaultTimeout
	}
	switch {
	case s.Interval < MinInterval || s.Interval > MaxInterval:
		return s, invalid("interval_seconds must be between 30 and 86400")
	case s.Timeout < MinTimeout || s.Timeout > MaxTimeout:
		return s, invalid("timeout_seconds must be between 1 and 20")
	case s.ExpectedStatus != 0 && (s.ExpectedStatus < 100 || s.ExpectedStatus > 599):
		return s, invalid("expected_status must be an HTTP status code, or 0 for any 2xx")
	}
	return s, nil
}
