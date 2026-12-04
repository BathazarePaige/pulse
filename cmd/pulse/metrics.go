package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"

	analyticsv1 "github.com/dev-marker/pulse/gen/pulse/analytics/v1"
	"github.com/dev-marker/pulse/gen/pulse/analytics/v1/analyticsv1connect"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/authz"
	"github.com/dev-marker/pulse/internal/platform/rpc"
)

// metrics prints Pulse's own numbers: this month's bridge of recurring
// revenue, or with -months, one line a month. On a laptop, it signs a staff
// token with admin's key, the way admin does, and asks analytics itself: the
// gateway has no route to these numbers. In production, admin's key never
// leaves admin.
func metrics(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("metrics", flag.ContinueOnError)
	months := flags.Int("months", 0, "a line for each of the last months")
	as := flags.String("as", "ops@pulse.test", "who's asking")
	if err := flags.Parse(args); err != nil {
		return err
	}
	key, err := authn.ParseKey(signingKey())
	if err != nil {
		return fmt.Errorf("STAFF_SIGNING_KEY: %w", err)
	}
	token, err := authn.NewStaffSigner(key).Sign(authn.Claims{
		Subject: authn.StaffSubject + *as, Name: *as, Permissions: []string{authz.MetricsRead},
	})
	if err != nil {
		return err
	}
	url := os.Getenv("ANALYTICS_URL")
	if url == "" {
		url = "http://localhost:8088"
	}
	client := rpc.NewClient(analyticsv1connect.NewMetricsServiceClient, url, slog.New(slog.DiscardHandler))
	res, err := client.GetMetrics(authn.WithToken(ctx, token),
		&analyticsv1.GetMetricsRequest{Months: int32(max(*months, 1))})
	if err != nil {
		return err
	}
	if *months > 0 {
		table(res)
		return nil
	}
	bridge(res)
	return nil
}

// bridge prints the newest month, from its opening MRR to its closing one.
func bridge(r *analyticsv1.GetMetricsResponse) {
	if len(r.GetMonths()) == 0 {
		fmt.Println("no changes yet")
		return
	}
	m := r.GetMonths()[len(r.GetMonths())-1]
	month := m.GetMonth().AsTime().Format("January 2006")
	fmt.Printf("Recurring revenue in %s, in %s\n", month, r.GetCurrency())
	line := func(sign, what string, amount int64, n int32, who string) {
		count := ""
		if who != "" {
			count = fmt.Sprintf("%4d %s", n, who)
		}
		fmt.Printf("%s %-14s %14s   %s\n", sign, what, dollars(amount), count)
	}
	line(" ", "opening", m.GetOpening(), m.GetCustomersStart(), "paying")
	line("+", "new", m.GetNew(), 0, "")
	line("+", "expansion", m.GetExpansion(), 0, "")
	line("-", "contraction", m.GetContraction(), 0, "")
	line("-", "churn", m.GetChurn(), m.GetCustomersLost(), "lost")
	line("+", "reactivation", m.GetReactivation(), 0, "")
	line("+", "standing", m.GetStanding(), 0, "")
	line("=", "closing", m.GetClosing(), m.GetCustomers(), "paying")
	same := "they agree"
	if r.GetClosingCheck() != m.GetClosing() {
		same = "they DON'T agree"
	}
	fmt.Printf("every customer's latest change, added up: %s, and %s\n", dollars(r.GetClosingCheck()), same)
	fmt.Printf("trials that ended: %d, and %d became customers\n",
		m.GetTrialsEnded(), m.GetTrialsConverted())
}

// table prints a month a line: where recurring revenue closed, how it moved,
// and the two kinds of churn.
func table(r *analyticsv1.GetMetricsResponse) {
	fmt.Printf("%-7s %12s %10s %10s %10s %10s %6s %7s %7s %7s\n", "month", "MRR", "new", "expansion",
		"lost", "returned", "paying", "churn", "rev.", "trials")
	for _, m := range r.GetMonths() {
		fmt.Printf("%-7s %12s %10s %10s %10s %10s %6d %7s %7s %7s\n",
			m.GetMonth().AsTime().Format("2006-01"), dollars(m.GetClosing()), dollars(m.GetNew()),
			dollars(m.GetExpansion()), dollars(m.GetContraction()+m.GetChurn()),
			dollars(m.GetReactivation()), m.GetCustomers(),
			percent(int64(m.GetCustomersLost()), int64(m.GetCustomersStart())),
			percent(m.GetChurn()+m.GetContraction(), m.GetOpening()),
			percent(int64(m.GetTrialsConverted()), int64(m.GetTrialsEnded())))
	}
}

// dollars is an amount in cents the way people write it: $12,400.00.
func dollars(cents int64) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	whole := fmt.Sprint(cents / 100)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	return fmt.Sprintf("%s$%s.%02d", sign, whole, cents%100)
}

// percent is part of all, to one decimal, or a dash when all is nothing.
func percent(part, all int64) string {
	if all == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(part)/float64(all))
}

// signingKey is the key admin signs with: STAFF_SIGNING_KEY, or on a laptop,
// the file api/stack.sh keeps it in.
func signingKey() string {
	if key := os.Getenv("STAFF_SIGNING_KEY"); key != "" {
		return key
	}
	key, _ := os.ReadFile("tmp/staff.key")
	return strings.TrimSpace(string(key))
}
