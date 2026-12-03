package main

import (
	"flag"
	"fmt"
	"net/http"
	"time"
)

// target serves a small site for our own checks to visit, on a laptop, where
// there's nothing public to look at. Each path behaves one way, every time.
func target(args []string) error {
	flags := flag.NewFlagSet("target", flag.ContinueOnError)
	addr := flags.String("addr", "127.0.0.1:9900", "the address to listen on")
	if err := flags.Parse(args); err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ok", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "ok")
	})
	// /slow answers after ?wait=, and after three seconds when it doesn't say.
	mux.HandleFunc("GET /slow", func(w http.ResponseWriter, r *http.Request) {
		wait, err := time.ParseDuration(r.URL.Query().Get("wait"))
		if err != nil {
			wait = 3 * time.Second
		}
		select {
		case <-time.After(wait):
			fmt.Fprintln(w, "ok, at last")
		case <-r.Context().Done():
		}
	})
	mux.HandleFunc("GET /broken", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "something broke", http.StatusInternalServerError)
	})
	// /api/ answers GET and nothing else, like plenty of APIs: any other method
	// is a 405.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		fmt.Fprintln(w, `{"status": "ok"}`)
	})
	// /files/ is a link signed for GET, like a storage bucket's: any other
	// method doesn't match the signature, and gets a 403.
	mux.HandleFunc("/files/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "the signature doesn't match", http.StatusForbidden)
			return
		}
		fmt.Fprintln(w, "%PDF-1.7")
	})
	// /moved redirects to a page of this site, and /inside to identity's port:
	// an address that no customer's site should ever send us to.
	mux.Handle("GET /moved", http.RedirectHandler("/ok", http.StatusFound))
	mux.Handle("GET /inside", http.RedirectHandler("http://localhost:8081/healthz", http.StatusFound))

	fmt.Println("target: listening on http://" + *addr)
	srv := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	return srv.ListenAndServe()
}
