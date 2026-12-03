package pay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
	"uuid"

	"github.com/dev-marker/pulse/internal/platform/money"
)

// Payfake is the provider we run on a laptop: cmd/payfake.
type Payfake struct {
	url, key string
	http     *http.Client
}

// NewPayfake returns a Provider that reaches payfake at url, with our secret key.
func NewPayfake(url, key string) *Payfake {
	return &Payfake{url: url, key: key, http: &http.Client{Timeout: 10 * time.Second}}
}

// Customer makes the customer once: the organization's ID is the key.
func (p *Payfake) Customer(ctx context.Context, org uuid.UUID, email string) (string, error) {
	var out struct{ ID string }
	in := map[string]string{"reference": org.String(), "email": email}
	err := p.post(ctx, "/v1/customers", "customer-"+org.String(), in, &out)
	return out.ID, err
}

// Attach makes a way to pay from a token.
func (p *Payfake) Attach(ctx context.Context, customer, token string) (string, error) {
	var out struct{ ID string }
	in := map[string]string{"token": token}
	err := p.post(ctx, "/v1/customers/"+customer+"/methods", "", in, &out)
	return out.ID, err
}

// charge is a charge as payfake writes it, in a request, an answer or an event.
type charge struct {
	ID       string            `json:"id,omitempty"`
	Customer string            `json:"customer"`
	Method   string            `json:"method"`
	Amount   int64             `json:"amount"`
	Currency string            `json:"currency"`
	Status   Status            `json:"status,omitempty"`
	Failure  string            `json:"failure,omitempty"`
	Metadata map[string]string `json:"metadata"`
}

// Charge asks for the money, under the charge's key.
func (p *Payfake) Charge(ctx context.Context, c Charge) (Payment, error) {
	in := charge{
		Customer: c.Customer, Method: c.Method,
		Amount: c.Amount.Amount, Currency: string(c.Amount.Currency),
		Metadata: map[string]string{"tenant": c.Tenant.String(), "invoice": c.Invoice.String()},
	}
	var out charge
	if err := p.post(ctx, "/v1/charges", c.Key, in, &out); err != nil {
		return Payment{}, err
	}
	return Payment{ID: out.ID, Status: out.Status, Reason: out.Failure}, nil
}

// post sends one request, with an idempotency key when there is one.
func (p *Payfake) post(ctx context.Context, path, key string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.url+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+p.key)
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	res, err := p.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		var problem struct{ Error string }
		_ = json.NewDecoder(res.Body).Decode(&problem)
		if res.StatusCode < 500 {
			return fmt.Errorf("%w: %s", ErrRefused, problem.Error)
		}
		return fmt.Errorf("payfake: %s: %d %s", path, res.StatusCode, problem.Error)
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// event is what payfake sends to our webhook.
type event struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Charge charge `json:"charge"`
}

// decode turns a webhook's body into an Event.
func decode(body []byte) (Event, error) {
	var e event
	if err := json.Unmarshal(body, &e); err != nil {
		return Event{}, fmt.Errorf("payfake: %w", err)
	}
	org, err := uuid.Parse(e.Charge.Metadata["tenant"])
	if err != nil {
		return Event{}, fmt.Errorf("payfake: an event with no tenant of ours: %w", err)
	}
	inv, err := uuid.Parse(e.Charge.Metadata["invoice"])
	if err != nil {
		return Event{}, fmt.Errorf("payfake: an event with no invoice of ours: %w", err)
	}
	return Event{
		ID:      e.ID,
		Payment: Payment{ID: e.Charge.ID, Status: e.Charge.Status, Reason: e.Charge.Failure},
		Amount:  money.New(e.Charge.Amount, money.Currency(e.Charge.Currency)),
		Tenant:  org, Invoice: inv,
	}, nil
}
