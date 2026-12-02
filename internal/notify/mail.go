// Package notify is Pulse's notification service. Today it does one thing: it
// welcomes the owner of a new organization.
package notify

import (
	"context"
	"fmt"
	"html"
	"net"
	"net/smtp"
	"time"
)

// A Mailer sends one email.
type Mailer interface {
	Send(ctx context.Context, to, subject, html string) error
}

// SMTPMailer hands email to an SMTP server. On a laptop that's Mailpit.
type SMTPMailer struct {
	addr, from string
}

// NewSMTPMailer returns a Mailer that sends through the server at addr.
func NewSMTPMailer(addr, from string) *SMTPMailer {
	return &SMTPMailer{addr: addr, from: from}
}

// Send delivers one HTML message. It gives up when ctx does.
func (m *SMTPMailer) Send(ctx context.Context, to, subject, html string) error {
	conn, err := new(net.Dialer).DialContext(ctx, "tcp", m.addr)
	if err != nil {
		return fmt.Errorf("mail: %w", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	host, _, _ := net.SplitHostPort(m.addr)
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("mail: %w", err)
	}
	defer client.Close()

	msg := fmt.Sprintf("From: Pulse <%s>\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\n"+
		"MIME-Version: 1.0\r\nContent-Type: text/html; charset=utf-8\r\n\r\n%s",
		m.from, to, subject, time.Now().UTC().Format(time.RFC1123Z), html)
	if err = client.Mail(m.from); err == nil {
		err = client.Rcpt(to)
	}
	if err != nil {
		return fmt.Errorf("mail: %w", err)
	}
	w, err := client.Data()
	if err == nil {
		_, err = w.Write([]byte(msg))
	}
	if err == nil {
		err = w.Close()
	}
	if err != nil {
		return fmt.Errorf("mail: %w", err)
	}
	return client.Quit()
}

// welcomeEmail is the message the owner of a new organization gets.
func welcomeEmail(org string) string {
	return `<div style="font: 16px/1.5 system-ui, sans-serif; margin: 40px">
<h2>Welcome to Pulse</h2>
<p>` + html.EscapeString(org) + ` is ready. Add your first monitor, and we'll start watching it.</p>
<p>If something of yours goes down, you'll hear it from us first.</p>
</div>
`
}
