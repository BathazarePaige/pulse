package pay

import (
	"context"
	"errors"
	"strings"
	"uuid"

	"github.com/stripe/stripe-go/v87"
)

// Stripe is the same three things, at Stripe, through its own library.
type Stripe struct {
	client *stripe.Client
}

// NewStripe returns a Provider that reaches Stripe with key. An empty url is
// Stripe itself, and anything else stands in for it, like stripe-mock.
func NewStripe(key, url string) *Stripe {
	var opts []stripe.ClientOption
	if url != "" {
		config := &stripe.BackendConfig{URL: stripe.String(url)}
		opts = append(opts, stripe.WithBackends(stripe.NewBackendsWithConfig(config)))
	}
	return &Stripe{client: stripe.NewClient(key, opts...)}
}

// Customer makes the customer once: the organization's ID is the key.
func (s *Stripe) Customer(ctx context.Context, org uuid.UUID, email string) (string, error) {
	params := &stripe.CustomerCreateParams{Metadata: map[string]string{"tenant": org.String()}}
	if email != "" {
		params.Email = stripe.String(email)
	}
	params.SetIdempotencyKey("customer-" + org.String())
	c, err := s.client.V1Customers.Create(ctx, params)
	if err != nil {
		return "", err
	}
	return c.ID, nil
}

// Attach makes a payment method from the token, and attaches it to customer.
func (s *Stripe) Attach(ctx context.Context, customer, token string) (string, error) {
	pm, err := s.client.V1PaymentMethods.Create(ctx, &stripe.PaymentMethodCreateParams{
		Type: stripe.String("card"), Card: &stripe.PaymentMethodCreateCardParams{Token: stripe.String(token)},
	})
	if err != nil {
		return "", err
	}
	attach := &stripe.PaymentMethodAttachParams{Customer: stripe.String(customer)}
	if _, err := s.client.V1PaymentMethods.Attach(ctx, pm.ID, attach); err != nil {
		return "", err
	}
	return pm.ID, nil
}

// Charge is a payment intent, confirmed at once, with nobody at the keyboard.
func (s *Stripe) Charge(ctx context.Context, c Charge) (Payment, error) {
	params := &stripe.PaymentIntentCreateParams{
		Amount:        stripe.Int64(c.Amount.Amount),
		Currency:      stripe.String(strings.ToLower(string(c.Amount.Currency))),
		Customer:      stripe.String(c.Customer),
		PaymentMethod: stripe.String(c.Method),
		Confirm:       stripe.Bool(true),
		OffSession:    stripe.Bool(true),
		Metadata:      map[string]string{"tenant": c.Tenant.String(), "invoice": c.Invoice.String()},
	}
	params.SetIdempotencyKey(c.Key)
	pi, err := s.client.V1PaymentIntents.Create(ctx, params)
	// A declined card is an answer, not a failure of ours.
	var declined *stripe.Error
	if errors.As(err, &declined) && declined.Type == stripe.ErrorTypeCard && declined.PaymentIntent != nil {
		return Payment{ID: declined.PaymentIntent.ID, Status: Failed, Reason: string(declined.Code)}, nil
	}
	if err != nil {
		return Payment{}, err
	}
	switch pi.Status {
	case stripe.PaymentIntentStatusSucceeded:
		return Payment{ID: pi.ID, Status: Succeeded}, nil
	case stripe.PaymentIntentStatusRequiresPaymentMethod, stripe.PaymentIntentStatusCanceled:
		return Payment{ID: pi.ID, Status: Failed, Reason: string(pi.Status)}, nil
	}
	return Payment{ID: pi.ID, Status: Pending}, nil
}
