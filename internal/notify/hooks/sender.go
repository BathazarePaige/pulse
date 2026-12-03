package hooks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dev-marker/pulse/internal/notify"
	"github.com/dev-marker/pulse/internal/platform/crypt"
	"github.com/dev-marker/pulse/internal/platform/egress"
	"github.com/dev-marker/pulse/internal/platform/tenant"
	"github.com/dev-marker/pulse/internal/platform/webhook"
)

const (
	workers     = 16               // attempts at once, in each copy of notify
	perEndpoint = 2                // of those, to any one endpoint, across every copy
	timeout     = 15 * time.Second // one attempt, from connecting to the last byte
	keep        = 256              // bytes of an answer we keep in the log
	lease       = time.Minute      // a claimed delivery that isn't done by then is due again

	userAgent = "Pulse-Webhooks/1.0 (+https://pulse.test/docs/webhooks)"
)

// A Schedule is how long a sender keeps trying.
type Schedule struct {
	Retries []time.Duration // after each failed attempt, the wait for the next
	Disable time.Duration   // an endpoint failing this long, with no success, is turned off
}

// A Sender sends what's due, for every organization. Every copy of notify runs
// one, and each claims its own deliveries.
type Sender struct {
	db     *pgxpool.Pool
	keys   *crypt.Keys
	client *http.Client
	plan   Schedule
	log    *slog.Logger
}

// NewSender returns a Sender that finds what's due in db, and connects only
// where guard allows.
func NewSender(
	db *pgxpool.Pool, keys *crypt.Keys, guard *egress.Guard, plan Schedule, log *slog.Logger,
) *Sender {
	transport := &http.Transport{
		DialContext:            guard.Dialer(5 * time.Second).DialContext,
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  timeout,
		MaxResponseHeaderBytes: 16 << 10,
		// No Proxy, on purpose: the guard would be checking the proxy's address.
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   timeout,
		// A webhook goes where its endpoint says, and nowhere else. A redirect
		// is an answer like any other, and it isn't a 2xx.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &Sender{db: db, keys: keys, client: client, plan: plan, log: log}
}

// Run sends until ctx is done. Four times a second it claims as many due
// deliveries as it has idle workers, and starts each one. It never waits for
// a slow one: that one holds its worker, and nothing else.
func (s *Sender) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	defer wg.Wait()
	busy := make(chan struct{}, workers)
	for {
		claimed, err := s.claim(ctx, workers-len(busy))
		if err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "webhooks: claim failed", "err", err)
		}
		for _, c := range claimed {
			busy <- struct{}{}
			wg.Go(func() {
				defer func() { <-busy }()
				s.attempt(tenant.With(ctx, c.Tenant), c.ID)
			})
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// Round claims what's due, sends it all, and returns when it's done.
func (s *Sender) Round(ctx context.Context) (int, error) {
	claimed, err := s.claim(ctx, workers)
	var wg sync.WaitGroup
	for _, c := range claimed {
		wg.Go(func() { s.attempt(tenant.With(ctx, c.Tenant), c.ID) })
	}
	wg.Wait()
	return len(claimed), err
}

// claimed is a delivery a sender has taken.
type claimed struct {
	ID, Tenant uuid.UUID
}

// claim takes up to n due deliveries, with no more than perEndpoint in flight
// to any endpoint, counting what every copy has in flight. Claims take turns
// behind one lock, so two copies can't both count the same free place.
func (s *Sender) claim(ctx context.Context, n int) ([]claimed, error) {
	if n == 0 {
		return nil, nil
	}
	var out []claimed
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('webhook_queue'))"); err != nil {
			return err
		}
		const claim = `WITH flying AS (
				SELECT endpoint_id, count(*) AS n FROM webhook_queue
				WHERE leased_until > now() GROUP BY endpoint_id
			), next AS (
				SELECT q.delivery_id, q.due_at, coalesce(f.n, 0)
					+ row_number() OVER (PARTITION BY q.endpoint_id ORDER BY q.due_at) AS place
				FROM webhook_queue q LEFT JOIN flying f USING (endpoint_id)
				WHERE q.due_at <= now() AND (q.leased_until IS NULL OR q.leased_until <= now())
			)
			UPDATE webhook_queue SET leased_until = now() + $3 * interval '1 second'
			WHERE delivery_id IN (SELECT delivery_id FROM next WHERE place <= $2 ORDER BY due_at LIMIT $1)
			RETURNING delivery_id, tenant_id`
		rows, _ := tx.Query(ctx, claim, n, perEndpoint, lease.Seconds())
		var err error
		out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[claimed])
		return err
	})
	return out, err
}

// delivery is what one attempt needs: the message, and where it goes.
type delivery struct {
	ID, Message, Endpoint uuid.UUID
	Attempts              int
	Body                  []byte
	URL                   string
	Secrets               []string // what it's signed with: opened only now, and never stored
	FailingSince          *time.Time
}

// stored is a delivery as its row has it: the secrets still sealed.
type stored struct {
	ID, Message, Endpoint uuid.UUID
	Attempts              int
	Body                  []byte
	URL                   string
	Secret                string
	Old                   *string // the secret before a rotation, while it still signs
	FailingSince          *time.Time
}

// errGone means a delivery isn't waiting any more: it was sent, or its
// endpoint was turned off or deleted.
var errGone = errors.New("not waiting any more")

// attempt sends one delivery once, and writes down how it went.
func (s *Sender) attempt(ctx context.Context, id uuid.UUID) {
	d, err := s.load(ctx, id)
	if errors.Is(err, errGone) {
		return
	}
	if err != nil {
		s.log.WarnContext(ctx, "webhooks: can't load a delivery", "delivery", id, "err", err)
		return
	}
	res := s.post(ctx, d)
	if err := s.record(ctx, d, res); err != nil {
		s.log.WarnContext(ctx, "webhooks: can't record an attempt", "delivery", id, "err", err)
	}
}

// load reads a delivery that's waiting, with its message and endpoint.
func (s *Sender) load(ctx context.Context, id uuid.UUID) (delivery, error) {
	var r stored
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		const get = `SELECT d.id, d.message_id, d.endpoint_id, d.attempts, m.body, e.url,
				e.secret_sealed, CASE WHEN e.old_until > now() THEN e.old_secret_sealed END,
				e.failing_since
			FROM webhook_deliveries d
			JOIN webhook_messages m ON m.id = d.message_id
			JOIN webhook_endpoints e ON e.id = d.endpoint_id
			WHERE d.id = $1 AND d.status = 'pending' AND e.disabled_at IS NULL`
		rows, _ := tx.Query(ctx, get, id)
		var err error
		r, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[stored])
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = tx.Exec(ctx, "DELETE FROM webhook_queue WHERE delivery_id = $1", id)
			return errors.Join(errGone, err)
		}
		return err
	})
	if err != nil {
		return delivery{}, err
	}
	return s.unseal(ctx, r)
}

// unseal opens a delivery's secrets just before it's signed. They live in
// memory for one attempt, and never reach the log.
func (s *Sender) unseal(ctx context.Context, r stored) (delivery, error) {
	d := delivery{
		ID: r.ID, Message: r.Message, Endpoint: r.Endpoint, Attempts: r.Attempts,
		Body: r.Body, URL: r.URL, FailingSince: r.FailingSince,
	}
	org, _ := tenant.From(ctx)
	secret, err := s.keys.Open(ctx, secretOf(org, r.Endpoint), r.Secret)
	if err != nil {
		return d, err
	}
	d.Secrets = append(d.Secrets, secret)
	if r.Old != nil {
		old, err := s.keys.Open(ctx, oldSecretOf(org, r.Endpoint), *r.Old)
		if err != nil {
			return d, err
		}
		d.Secrets = append(d.Secrets, old)
	}
	return d, nil
}

// result is how one attempt went.
type result struct {
	At       time.Time
	Status   int // 0 when no answer came
	Took     time.Duration
	Response string
	Error    string
}

func (r result) ok() bool { return r.Status >= 200 && r.Status <= 299 }

// post makes one attempt: the message's body, exactly as it's stored, signed
// for this moment with each of the endpoint's secrets.
func (s *Sender) post(ctx context.Context, d delivery) result {
	res := result{At: time.Now()}
	defer func() { res.Took = time.Since(res.At) }()
	id := d.Message.String()
	signature, err := webhook.Sign(id, res.At, d.Body, d.Secrets...)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.URL, bytes.NewReader(d.Body))
	if err != nil {
		res.Error = "the URL can't be sent to"
		return res
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("webhook-id", id)
	req.Header.Set("webhook-timestamp", strconv.FormatInt(res.At.Unix(), 10))
	req.Header.Set("webhook-signature", signature)
	resp, err := s.client.Do(req)
	if err != nil {
		res.Error = reason(err)
		return res
	}
	defer resp.Body.Close()
	res.Status = resp.StatusCode
	first, _ := io.ReadAll(io.LimitReader(resp.Body, keep))
	res.Response = strings.ToValidUTF8(string(first), "")
	return res
}

// reason says in a few words why an attempt got no answer.
func reason(err error) string {
	var refused *egress.Refusal
	var slow interface{ Timeout() bool }
	switch {
	case errors.As(err, &refused):
		return fmt.Sprintf("refused: %s is %s", refused.Addr, refused.What)
	case errors.As(err, &slow) && slow.Timeout():
		return fmt.Sprintf("no answer in %s", timeout)
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	}
	return "no answer: " + err.Error()
}

// record writes down an attempt, and what happens next: delivered, a wait
// for the next try, failed for good, or the endpoint turned off.
func (s *Sender) record(ctx context.Context, d delivery, res result) error {
	return tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		const attempt = `INSERT INTO webhook_attempts
			(tenant_id, delivery_id, at, status_code, took_ms, response, error)
			VALUES ($1, $2, $3, nullif($4, 0), $5, nullif($6, ''), nullif($7, ''))`
		org, _ := tenant.From(ctx)
		_, err := tx.Exec(ctx, attempt, org, d.ID, res.At, res.Status, res.Took.Milliseconds(),
			res.Response, res.Error)
		if err != nil {
			return err
		}
		tries := d.Attempts + 1
		switch {
		case res.ok():
			s.log.InfoContext(ctx, "webhooks: delivered", "delivery", d.ID, "status", res.Status)
			return s.finish(ctx, tx, d, "delivered", tries, nil)
		case res.Status == http.StatusGone:
			return s.disable(ctx, tx, d, tries, "it answered 410 Gone")
		}
		since := res.At
		if d.FailingSince != nil {
			since = *d.FailingSince
		}
		if res.At.Sub(since) >= s.plan.Disable {
			why := fmt.Sprintf("every attempt for %s has failed", res.At.Sub(since).Round(time.Second))
			return s.disable(ctx, tx, d, tries, why)
		}
		if tries > len(s.plan.Retries) {
			s.log.WarnContext(ctx, "webhooks: failed for good", "delivery", d.ID, "tries", tries)
			return s.finish(ctx, tx, d, "failed", tries, &since)
		}
		wait := jitter(s.plan.Retries[tries-1])
		s.log.WarnContext(ctx, "webhooks: failed, will try again", "delivery", d.ID,
			"in", wait.Round(100*time.Millisecond).String(), "status", res.Status, "err", res.Error)
		const again = `UPDATE webhook_deliveries SET attempts = $2 WHERE id = $1`
		if _, err := tx.Exec(ctx, again, d.ID, tries); err != nil {
			return err
		}
		const later = `UPDATE webhook_queue SET due_at = $2, leased_until = NULL WHERE delivery_id = $1`
		if _, err := tx.Exec(ctx, later, d.ID, res.At.Add(wait)); err != nil {
			return err
		}
		return s.failing(ctx, tx, d, &since)
	})
}

// finish ends a delivery, delivered or failed, and takes it off the queue.
func (s *Sender) finish(
	ctx context.Context, tx pgx.Tx, d delivery, status string, tries int, since *time.Time,
) error {
	const done = `UPDATE webhook_deliveries SET status = $2, attempts = $3 WHERE id = $1`
	if _, err := tx.Exec(ctx, done, d.ID, status, tries); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM webhook_queue WHERE delivery_id = $1", d.ID); err != nil {
		return err
	}
	return s.failing(ctx, tx, d, since)
}

// failing keeps when an endpoint started failing: since, or nil once it succeeds.
func (s *Sender) failing(ctx context.Context, tx pgx.Tx, d delivery, since *time.Time) error {
	const set = `UPDATE webhook_endpoints SET failing_since = $2 WHERE id = $1`
	_, err := tx.Exec(ctx, set, d.Endpoint, since)
	return err
}

// disable turns an endpoint off: this delivery and everything queued for it
// fail, and the organization's owners and admins hear why.
func (s *Sender) disable(ctx context.Context, tx pgx.Tx, d delivery, tries int, why string) error {
	s.log.WarnContext(ctx, "webhooks: endpoint turned off", "endpoint", d.Endpoint, "why", why)
	if err := s.finish(ctx, tx, d, "failed", tries, nil); err != nil {
		return err
	}
	const off = `UPDATE webhook_endpoints SET disabled_at = now(), disabled_why = $2, updated_at = now()
		WHERE id = $1 AND disabled_at IS NULL`
	tag, err := tx.Exec(ctx, off, d.Endpoint, why)
	if err != nil || tag.RowsAffected() == 0 {
		return err // or another attempt turned it off first, and said so
	}
	const queued = `WITH q AS (DELETE FROM webhook_queue WHERE endpoint_id = $1 RETURNING delivery_id)
		UPDATE webhook_deliveries SET status = 'failed' WHERE id IN (SELECT delivery_id FROM q)`
	if _, err := tx.Exec(ctx, queued, d.Endpoint); err != nil {
		return err
	}
	var org string
	const name = `SELECT coalesce(
		(SELECT name FROM organizations WHERE tenant_id = $1), 'Your organization')`
	tid, _ := tenant.From(ctx)
	if err := tx.QueryRow(ctx, name, tid).Scan(&org); err != nil {
		return err
	}
	data := notify.Endpoint{Org: org, URL: d.URL, Why: why}
	return notify.Notify(ctx, tx, notify.EndpointDisabled, data, time.Now())
}

// jitter spreads a wait by up to a fifth either way, so deliveries that
// failed together don't all come back in the same second.
func jitter(d time.Duration) time.Duration {
	return d - d/5 + rand.N(2*d/5+1)
}
