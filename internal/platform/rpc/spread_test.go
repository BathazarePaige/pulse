package rpc

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// spreadOver sends n calls to monitor through a spread whose resolver answers
// with each of answers in turn, and returns where each call went.
func spreadOver(t *testing.T, n int, every time.Duration, answers ...[]string) []string {
	t.Helper()
	var went []string
	s := &spread{every: every,
		next: roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.Host != "monitor:8082" {
				t.Fatalf("Host is %q, want the service's name", r.Host)
			}
			went = append(went, r.URL.Host)
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
		}),
		lookup: func(context.Context, string) ([]string, error) {
			if len(answers) == 0 {
				return nil, errors.New("no such host")
			}
			ips := answers[0]
			answers = answers[1:]
			return ips, nil
		},
	}
	const call = "http://monitor:8082/pulse.monitor.v1.MonitorService/GetMonitor"
	for range n {
		req, _ := http.NewRequest(http.MethodPost, call, nil)
		if _, err := s.RoundTrip(req); err != nil {
			t.Fatal(err)
		}
	}
	return went
}

// Calls take turns between every copy the name answers with.
func TestSpread(t *testing.T) {
	went := spreadOver(t, 4, time.Hour, []string{"10.244.0.9", "10.244.0.7"})
	slices.Sort(went)
	want := []string{"10.244.0.7:8082", "10.244.0.7:8082", "10.244.0.9:8082", "10.244.0.9:8082"}
	if !slices.Equal(went, want) {
		t.Fatalf("calls went to %v, want %v", went, want)
	}
}

// A copy that stops is gone at the next look, and a look that fails keeps what we had.
func TestSpreadLooksAgain(t *testing.T) {
	went := spreadOver(t, 3, 0, []string{"10.244.0.7", "10.244.0.9"}, []string{"10.244.0.9"})
	if went[1] != "10.244.0.9:8082" || went[2] != "10.244.0.9:8082" {
		t.Fatalf("calls went to %v, want the copy that's left", went)
	}
}
