package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sync"
	"time"
)

// lag plays a network having a bad moment, in front of the gateway. It
// passes every request on at once, and holds back the answer to the next
// POST, as if it were lost on the way back. The work behind it is done all
// the same. After that, it lets answers through for five seconds.
func lag(args []string) error {
	flags := flag.NewFlagSet("lag", flag.ContinueOnError)
	addr := flags.String("addr", "127.0.0.1:8094", "where to listen")
	to := flags.String("to", "http://localhost:8080", "the gateway")
	hold := flags.Duration("hold", 3*time.Second, "how long to hold an answer back")
	if err := flags.Parse(args); err != nil {
		return err
	}
	gateway, err := url.Parse(*to)
	if err != nil {
		return err
	}
	var mu sync.Mutex
	var last time.Time
	proxy := httputil.NewSingleHostReverseProxy(gateway)
	proxy.ErrorLog = log.New(io.Discard, "", 0)
	proxy.ModifyResponse = func(res *http.Response) error {
		mu.Lock()
		held := res.Request.Method == http.MethodPost && time.Since(last) > 5*time.Second
		if held {
			last = time.Now()
		}
		mu.Unlock()
		if held {
			fmt.Printf("lag: %s %s done, %d, and its answer held back for %s\n",
				res.Request.Method, res.Request.URL.Path, res.StatusCode, *hold)
			time.Sleep(*hold)
		}
		return nil
	}
	fmt.Println("lag: listening on", *addr)
	return http.ListenAndServe(*addr, proxy)
}
