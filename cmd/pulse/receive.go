package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev-marker/pulse/internal/platform/webhook"
)

// receive is a webhook receiver of our own, the kind a customer runs to hear
// from Pulse. It prints a line for every request. POST /mode?answer=500 or
// ?wait=20s changes how it answers, to play a receiver that's broken or slow.
func receive(args []string) error {
	flags := flag.NewFlagSet("receive", flag.ContinueOnError)
	addr := flags.String("addr", "127.0.0.1:9901", "the address to listen on")
	secret := flags.String("secret", "", "the endpoint's signing secret, whsec_...")
	slow := flags.Duration("wait", 0, "how long to take over every answer")
	if err := flags.Parse(args); err != nil {
		return err
	}
	var mu sync.Mutex
	answer, wait, seen := http.StatusNoContent, *slow, map[string]bool{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			http.Error(w, "too big", http.StatusRequestEntityTooLarge)
			return
		}
		now := time.Now()
		mu.Lock()
		status, took := answer, wait
		mu.Unlock()
		time.Sleep(took) // a slow system is slow before it checks anything
		if r.Context().Err() != nil {
			fmt.Printf("%s  the sender stopped waiting\n", now.Format(time.TimeOnly))
			return
		}
		if err := webhook.Verify(*secret, r.Header, body, now); err != nil {
			fmt.Printf("%s  refused: %v\n", now.Format(time.TimeOnly), err)
			http.Error(w, "not signed by Pulse", http.StatusUnauthorized)
			return
		}
		if sigs := r.Header.Get("webhook-signature"); strings.Contains(sigs, " ") {
			fmt.Printf("webhook-signature: %s\n", sigs)
		}
		var hook struct {
			Type      string    `json:"type"`
			Timestamp time.Time `json:"timestamp"`
			Data      struct {
				Name string `json:"name"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &hook); err != nil {
			http.Error(w, "not JSON", http.StatusBadRequest)
			return
		}
		id := r.Header.Get("webhook-id")
		line := fmt.Sprintf("%s  %-14s %-5s %s  …%s", now.Format(time.TimeOnly), hook.Type,
			hook.Data.Name, late(now, hook.Timestamp), id[max(0, len(id)-6):])
		mu.Lock()
		defer mu.Unlock()
		switch {
		case status > 299:
			fmt.Printf("%s  answered %d, on purpose\n", line, status)
			http.Error(w, "failing on purpose", status)
		case seen[id]:
			fmt.Printf("%s  seen before, skipped\n", line)
			w.WriteHeader(status)
		default:
			seen[id] = true
			fmt.Printf("%s  verified\n", line)
			w.WriteHeader(status)
		}
	})
	mux.HandleFunc("POST /mode", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if n, err := strconv.Atoi(r.URL.Query().Get("answer")); err == nil {
			answer = n
		}
		if d, err := time.ParseDuration(r.URL.Query().Get("wait")); err == nil {
			wait = d
		}
		fmt.Fprintf(w, "answering %d after %s\n", answer, wait)
	})
	fmt.Println("receive: listening on http://" + *addr)
	srv := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	return srv.ListenAndServe()
}

// late says how long after it happened a webhook arrived.
func late(now, at time.Time) string {
	if at.IsZero() {
		return "with no timestamp"
	}
	return fmt.Sprintf("%5.1fs after it happened", now.Sub(at).Seconds())
}
