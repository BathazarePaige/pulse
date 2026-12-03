// Package notify is Pulse's notification service: it hears what happened,
// decides who should know, and tells them, by email and in their inbox.
package notify

import (
	"context"
	"crypto/rand"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"strings"
	"time"
)

// A Mailer sends one email.
type Mailer interface {
	Send(ctx context.Context, to string, m Message) error
}

// SMTPMailer hands email to an SMTP server. On a laptop that's Mailpit.
type SMTPMailer struct {
	addr, from string
}

// NewSMTPMailer returns a Mailer that sends through the server at addr.
func NewSMTPMailer(addr, from string) *SMTPMailer {
	return &SMTPMailer{addr: addr, from: from}
}

// Send delivers one message, as HTML with the plain text beside it, for
// whoever reads mail without HTML. It gives up when ctx does.
func (m *SMTPMailer) Send(ctx context.Context, to string, msg Message) error {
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

	if err = client.Mail(m.from); err == nil {
		err = client.Rcpt(to)
	}
	if err != nil {
		return fmt.Errorf("mail: %w", err)
	}
	w, err := client.Data()
	if err == nil {
		_, err = w.Write([]byte(m.compose(to, msg)))
	}
	if err == nil {
		err = w.Close()
	}
	if err != nil {
		return fmt.Errorf("mail: %w", err)
	}
	return client.Quit()
}

// compose writes the message the way mail servers expect it: headers, then
// the two versions, each in a part of its own.
func (m *SMTPMailer) compose(to string, msg Message) string {
	boundary := rand.Text()
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	return fmt.Sprintf("From: Pulse <%s>\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\n"+
		"Content-Type: multipart/alternative; boundary=%s\r\n\r\n"+
		"--%[5]s\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%[6]s\r\n"+
		"--%[5]s\r\nContent-Type: text/html; charset=utf-8\r\n\r\n%[7]s\r\n"+
		"--%[5]s--\r\n",
		m.from, to, mime.QEncoding.Encode("utf-8", msg.Subject), time.Now().UTC().Format(time.RFC1123Z),
		boundary, crlf(msg.Text), crlf(msg.HTML))
}
