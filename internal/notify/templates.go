package notify

import (
	"embed"
	"fmt"
	htmltemplate "html/template"
	"strconv"
	"strings"
	texttemplate "text/template"
	"time"
)

// Every message's template is a file of its own, with three parts: the
// subject, the plain text, and the HTML, which goes inside one layout.
//
//go:embed templates/*.tmpl
var pages embed.FS

// A Message is what we send somebody: a subject, and the same words as HTML
// and as plain text.
type Message struct {
	Subject, HTML, Text string
}

// funcs is what every template may call.
var funcs = map[string]any{
	"when":    when,
	"took":    took,
	"day":     day,
	"dollars": dollars,
}

// render fills the template called name with data.
func render(name string, data any) (Message, error) {
	file := "templates/" + name + ".tmpl"
	text, err := texttemplate.New(name).Funcs(funcs).ParseFS(pages, file)
	if err != nil {
		return Message{}, err
	}
	html, err := htmltemplate.New(name).Funcs(funcs).ParseFS(pages, "templates/layout.tmpl", file)
	if err != nil {
		return Message{}, err
	}
	var subject, plain, page strings.Builder
	if err := text.ExecuteTemplate(&subject, "subject", data); err != nil {
		return Message{}, err
	}
	if err := text.ExecuteTemplate(&plain, "text", data); err != nil {
		return Message{}, err
	}
	if err := html.ExecuteTemplate(&page, "layout", data); err != nil {
		return Message{}, err
	}
	return Message{
		Subject: strings.TrimSpace(subject.String()), HTML: page.String(), Text: plain.String(),
	}, nil
}

// when is a moment, the way somebody reads it at three in the morning.
func when(t time.Time) string {
	return t.UTC().Format("Mon 2 Jan at 15:04:05 UTC")
}

// day is a date the way a person writes it.
func day(t time.Time) string {
	return t.UTC().Format("Mon 2 Jan")
}

// dollars is an amount in cents the way people write it: $12,400.00.
func dollars(cents int64) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	whole := strconv.FormatInt(cents/100, 10)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	return fmt.Sprintf("%s$%s.%02d", sign, whole, cents%100)
}

// took is how long something lasted, to the nearest unit worth saying.
func took(d time.Duration) string {
	switch {
	case d < time.Minute:
		return plural(int(d.Round(time.Second).Seconds()), "second")
	case d < time.Hour:
		return plural(int(d.Round(time.Minute).Minutes()), "minute")
	}
	d = d.Round(time.Minute)
	h, m := int(d.Hours()), int(d.Minutes())%60
	if m == 0 {
		return plural(h, "hour")
	}
	return plural(h, "hour") + " and " + plural(m, "minute")
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// shown is how many monitors one message lists by name.
const shown = 10

// One is the alert when there's only one, and nil when there are more.
func (a Alerts) One() *Alert {
	if len(a.Monitors) != 1 {
		return nil
	}
	return &a.Monitors[0]
}

// Shown is the monitors a message lists by name.
func (a Alerts) Shown() []Alert {
	return a.Monitors[:min(len(a.Monitors), shown)]
}

// More is how many it doesn't.
func (a Alerts) More() int {
	return max(len(a.Monitors)-shown, 0)
}
