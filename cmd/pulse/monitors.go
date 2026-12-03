package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"uuid"

	"github.com/dev-marker/pulse/api"
)

// monitors prints every monitor the key can see, and how many pages that took.
func monitors(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("monitors", flag.ContinueOnError)
	size := flags.Int("page", 20, "monitors to a page")
	if err := flags.Parse(args); err != nil {
		return err
	}
	c, err := newClient()
	if err != nil {
		return err
	}
	n := 0
	pages, err := every(ctx, c, *size, func(m api.Monitor) {
		n++
		fmt.Printf("%s  %-7s  %s\n", m.Id, m.Status, m.Name)
	})
	if err != nil {
		return err
	}
	fmt.Printf("%d monitors, pages read: %d\n", n, pages)
	return nil
}

// every hands each monitor the key can see to each, page by page. It sends
// next_cursor back as it came, and stops when there's none.
func every(ctx context.Context, c *api.ClientWithResponses, size int, each func(api.Monitor)) (int, error) {
	params := &api.ListMonitorsParams{Limit: &size}
	for pages := 1; ; pages++ {
		res, err := c.ListMonitorsWithResponse(ctx, params)
		if err != nil {
			return pages, err
		}
		if res.JSON200 == nil {
			return pages, problem(res.HTTPResponse, res.Body)
		}
		for _, m := range res.JSON200.Monitors {
			each(m)
		}
		if res.JSON200.NextCursor == nil {
			return pages, nil
		}
		params.Cursor = res.JSON200.NextCursor
	}
}

// create adds a monitor. Its Idempotency-Key is made once, before the first
// try, so every try is the same request, and a retry can't make a second one.
func create(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("create", flag.ContinueOnError)
	name := flags.String("name", "", "what to call it")
	url := flags.String("url", "", "the address to watch")
	if err := flags.Parse(args); err != nil {
		return err
	}
	c, err := newClient()
	if err != nil {
		return err
	}
	key := uuid.NewV7().String()
	params, body := &api.CreateMonitorParams{IdempotencyKey: &key}, api.NewMonitor{Name: *name, Url: *url}
	res, err := c.CreateMonitorWithResponse(ctx, params, body)
	if err != nil {
		return err
	}
	if res.JSON201 == nil {
		return problem(res.HTTPResponse, res.Body)
	}
	fmt.Printf("created %s  %s\n", res.JSON201.Id, res.JSON201.Name)
	if res.HTTPResponse.Header.Get("Idempotent-Replayed") == "true" {
		fmt.Println("(that's the answer to an earlier try: nothing was made twice)")
	}
	return nil
}

// checks prints a monitor's latest checks, newest first.
func checks(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: pulse checks <monitor id>")
	}
	id, err := uuid.Parse(args[0])
	if err != nil {
		return err
	}
	c, err := newClient()
	if err != nil {
		return err
	}
	res, err := c.ListChecksWithResponse(ctx, id, &api.ListChecksParams{})
	if err != nil {
		return err
	}
	if res.JSON200 == nil {
		return problem(res.HTTPResponse, res.Body)
	}
	for _, check := range res.JSON200.Checks {
		fmt.Printf("%s  up %-5v  %d  %.1f ms\n", check.StartedAt.Format("15:04:05"), check.Up,
			check.StatusCode, check.TimingsMs.Total)
	}
	return nil
}

// problem is the error for an answer that isn't the one we wanted: its status,
// and the problem document's detail.
func problem(res *http.Response, body []byte) error {
	var p api.Problem
	_ = json.Unmarshal(body, &p)
	if p.Detail != nil {
		return fmt.Errorf("%s: %s", res.Status, *p.Detail)
	}
	return errors.New(res.Status)
}
