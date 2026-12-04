package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"time"
	"uuid"

	"github.com/dev-marker/pulse/api"
)

// report prints what the organization's checks add up to, over the last
// -days days, a line per monitor and one for all of them: what a customer's
// own dashboard would ask for, with a key.
func report(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("report", flag.ContinueOnError)
	days := flags.Int("days", 30, "how many days back")
	if err := flags.Parse(args); err != nil {
		return err
	}
	c, err := newClient()
	if err != nil {
		return err
	}
	from := time.Now().UTC().AddDate(0, 0, -*days)
	res, err := c.GetReportWithResponse(ctx, &api.GetReportParams{From: &from})
	if err != nil {
		return err
	}
	if res.JSON200 == nil {
		return problem(res.HTTPResponse, res.Body)
	}
	// The report knows monitors by their IDs. The names are on the first page of them.
	names := map[uuid.UUID]string{}
	limit := 100
	page, err := c.ListMonitorsWithResponse(ctx, &api.ListMonitorsParams{Limit: &limit})
	if err == nil && page.JSON200 != nil {
		for _, m := range page.JSON200.Monitors {
			names[m.Id] = m.Name
		}
	}
	r := res.JSON200
	fmt.Printf("%-24s %9s %9s %8s %8s %8s\n", "monitor", "checks", "uptime", "p50 ms", "p95 ms", "p99 ms")
	line := func(name string, s api.Stats) {
		fmt.Printf("%-24s %9d %8.3f%% %8.1f %8.1f %8.1f\n",
			name, s.Checks, s.Uptime, s.P50Ms, s.P95Ms, s.P99Ms)
	}
	for _, m := range r.Monitors {
		line(cmp.Or(names[m.MonitorId], m.MonitorId.String()), m.Stats)
	}
	line(fmt.Sprintf("all, since %s", r.From.Format(time.DateOnly)), r.Total)
	return nil
}
