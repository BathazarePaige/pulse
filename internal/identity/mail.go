package identity

import (
	"context"
	"fmt"
	"html"
	"net"
	"net/smtp"
	"time"
)

// A Mailer sends one email. Today identity sends its own, through this interface.
// A notification service takes that job over later, and only this file changes.
type Mailer interface {
	Send(ctx context.Context, to, subject, html string) error
}

// SMTPMailer hands email to an SMTP server. On a laptop that's Mailpit, which
// keeps every message and delivers none.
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

// verifyEmail is the message a new user gets.
func verifyEmail(link string) string {
	return `<div style="font: 16px/1.5 system-ui, sans-serif; margin: 40px">
<h2>Welcome to Pulse</h2>
<p>One click, and we know this address is yours.</p>
<p><a href="` + link + `">Confirm my email</a></p>
<p>The link works once, for 24 hours. If you didn't sign up, ignore this message.</p>
</div>
`
}

// resetEmail is the message for somebody who forgot their password.
func resetEmail(link string) string {
	return `<div style="font: 16px/1.5 system-ui, sans-serif; margin: 40px">
<h2>Reset your password</h2>
<p>Somebody asked for a new password for this address. If that was you:</p>
<p><a href="` + link + `">Choose a new password</a></p>
<p>The link works once, for one hour. If it wasn't you, ignore this message, and nothing changes.</p>
</div>
`
}

// inviteEmail is the message for somebody who's been invited to an organization.
func inviteEmail(org, by, link string) string {
	return `<div style="font: 16px/1.5 system-ui, sans-serif; margin: 40px">
<h2>Join ` + html.EscapeString(org) + ` on Pulse</h2>
<p>` + html.EscapeString(by) + ` invited you to their team.</p>
<p><a href="` + html.EscapeString(link) + `">Accept the invitation</a></p>
<p>The link works once, for seven days. If you don't know them, ignore this message.</p>
</div>
`
}
