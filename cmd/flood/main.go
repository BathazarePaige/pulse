// Command flood plays a customer's program calling our API. With no pause,
// it's a script with a bug in it: a loop that asks as fast as it can. With a
// pause, it's a dashboard. It prints how many answers came, how fast they
// were, and what they said.
package main

import (
	"flag"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

func main() {
	at := flag.String("at", "8080", "the gateways' ports, with commas between them")
	path := flag.String("path", "/v1/monitors", "what to ask for")
	keys := flag.String("keys", "", "API keys with commas between them, or a file with one a line")
	loops := flag.Int("loops", 32, "loops at once")
	pause := flag.Duration("pause", 0, "how long each loop waits between two requests")
	length := flag.Duration("for", 10*time.Second, "how long")
	most := flag.Int("n", 0, "how many requests in all, if not as many as fit")
	flag.Parse()
	all := strings.Split(*keys, ",")
	if file, err := os.ReadFile(*keys); err == nil {
		all = strings.Fields(string(file))
	}
	var urls []string
	for port := range strings.SplitSeq(*at, ",") {
		urls = append(urls, "http://localhost:"+port+*path)
	}
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: *loops}}

	var mu sync.Mutex
	var took []time.Duration
	answers := map[int]int{}
	if *most > 0 {
		fmt.Printf("%d loops, %d requests\n", *loops, *most)
	} else {
		fmt.Printf("%d loops, for %s\n", *loops, *length)
	}
	start := time.Now()
	end := start.Add(*length)
	var wg sync.WaitGroup
	for i := range *loops {
		wg.Go(func() {
			for n := i; time.Now().Before(end) && (*most == 0 || n < *most); n += *loops {
				req, _ := http.NewRequest("GET", urls[n%len(urls)], nil)
				req.Header.Set("Authorization", "Bearer "+all[n%len(all)])
				sent, status := time.Now(), 0
				if res, err := client.Do(req); err == nil {
					res.Body.Close()
					status = res.StatusCode
				}
				mu.Lock()
				took, answers[status] = append(took, time.Since(sent)), answers[status]+1
				mu.Unlock()
				time.Sleep(*pause)
			}
		})
	}
	wg.Wait()

	slices.Sort(took)
	ms := func(d time.Duration) string { return fmt.Sprintf("%.1f ms", float64(d.Microseconds())/1000) }
	fmt.Printf("%d requests, %.0f a second, median %s, slowest 1%% %s\n", len(took),
		float64(len(took))/time.Since(start).Seconds(), ms(took[len(took)/2]), ms(took[len(took)*99/100]))
	for _, status := range slices.Sorted(maps.Keys(answers)) {
		fmt.Printf("  %d: %d\n", status, answers[status])
	}
}
