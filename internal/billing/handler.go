package billing

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/internal/billing/pay"
	"github.com/dev-marker/pulse/internal/platform/money"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Handler serves BillingService, the contract in billing.proto.
type Handler struct {
	store    *Store
	provider pay.Provider
	secret   string // what the provider signs its webhooks with
}

// NewHandler returns a Handler that keeps everything in store, and gets paid
// through provider.
func NewHandler(store *Store, provider pay.Provider, webhookSecret string) *Handler {
	return &Handler{store: store, provider: provider, secret: webhookSecret}
}

// ListPlans returns every plan on offer, with its prices.
func (h *Handler) ListPlans(
	ctx context.Context, _ *billingv1.ListPlansRequest,
) (*billingv1.ListPlansResponse, error) {
	prices, err := h.store.Prices(ctx)
	if err != nil {
		return nil, coded(err)
	}
	res := &billingv1.ListPlansResponse{}
	for _, p := range prices {
		if n := len(res.Plans); n == 0 || res.Plans[n-1].GetId() != p.PlanID {
			res.Plans = append(res.Plans, &billingv1.Plan{Id: p.PlanID, Name: p.PlanName})
		}
		plan := res.Plans[len(res.Plans)-1]
		plan.Prices = append(plan.Prices, &billingv1.Price{
			Id: p.ID, Interval: string(p.Interval), Amount: toMoney(p.Amount),
		})
	}
	return res, nil
}

// GetSubscription returns the organization's subscription.
func (h *Handler) GetSubscription(
	ctx context.Context, _ *billingv1.GetSubscriptionRequest,
) (*billingv1.GetSubscriptionResponse, error) {
	sub, err := h.store.Subscription(ctx)
	if err != nil {
		return nil, coded(err)
	}
	return &billingv1.GetSubscriptionResponse{Subscription: toProto(sub)}, nil
}

// StartSubscription ends the trial now, so its workflow charges it at once.
func (h *Handler) StartSubscription(
	ctx context.Context, _ *billingv1.StartSubscriptionRequest,
) (*billingv1.StartSubscriptionResponse, error) {
	sub, err := h.store.PayNow(ctx, time.Now().UTC())
	if err != nil {
		return nil, coded(err)
	}
	return &billingv1.StartSubscriptionResponse{Subscription: toProto(sub)}, nil
}

// PreviewChange works out what moving to another price would cost right now.
func (h *Handler) PreviewChange(
	ctx context.Context, req *billingv1.PreviewChangeRequest,
) (*billingv1.PreviewChangeResponse, error) {
	to, err := h.store.Price(ctx, req.GetPriceId())
	if err != nil {
		return nil, coded(err)
	}
	sub, err := h.store.Subscription(ctx)
	if err != nil {
		return nil, coded(err)
	}
	c, err := Quote(sub, to, time.Now().UTC())
	if err != nil {
		return nil, coded(err)
	}
	change, err := changeProto(c)
	if err != nil {
		return nil, coded(err)
	}
	return &billingv1.PreviewChangeResponse{Change: change}, nil
}

// ChangePrice moves to another price, and records what it costs.
func (h *Handler) ChangePrice(
	ctx context.Context, req *billingv1.ChangePriceRequest,
) (*billingv1.ChangePriceResponse, error) {
	to, err := h.store.Price(ctx, req.GetPriceId())
	if err != nil {
		return nil, coded(err)
	}
	sub, c, err := h.store.ChangePrice(ctx, to, time.Now().UTC())
	if err != nil {
		return nil, coded(err)
	}
	change, err := changeProto(c)
	if err != nil {
		return nil, coded(err)
	}
	return &billingv1.ChangePriceResponse{Subscription: toProto(sub), Change: change}, nil
}

// CancelSubscription stops the subscription when the period ends.
func (h *Handler) CancelSubscription(
	ctx context.Context, _ *billingv1.CancelSubscriptionRequest,
) (*billingv1.CancelSubscriptionResponse, error) {
	sub, err := h.store.Ask(ctx, CancelRequested, time.Now().UTC(), "subscription.cancel_requested")
	if err != nil {
		return nil, coded(err)
	}
	return &billingv1.CancelSubscriptionResponse{Subscription: toProto(sub)}, nil
}

// UndoCancel keeps the subscription going after the period ends, after all.
func (h *Handler) UndoCancel(
	ctx context.Context, _ *billingv1.UndoCancelRequest,
) (*billingv1.UndoCancelResponse, error) {
	sub, err := h.store.Ask(ctx, CancelUndone, time.Now().UTC(), "subscription.cancel_undone")
	if err != nil {
		return nil, coded(err)
	}
	return &billingv1.UndoCancelResponse{Subscription: toProto(sub)}, nil
}

// coded gives an error from billing the code a caller can act on.
func coded(err error) error {
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrNoInvoice):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, pay.ErrRefused):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, ErrNoWayToPay), errors.Is(err, ErrWrongAmount):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, ErrNoSuchPrice):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, ErrNotAllowed), errors.Is(err, ErrSamePrice), errors.Is(err, ErrOutside),
		errors.Is(err, money.ErrCurrency):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, tenant.ErrNoTenant):
		return connect.NewError(connect.CodePermissionDenied, errors.New("this call needs a tenant"))
	}
	return err
}

func toMoney(m money.Money) *billingv1.Money {
	return &billingv1.Money{Amount: m.Amount, Currency: string(m.Currency)}
}

func toProto(sub Subscription) *billingv1.Subscription {
	out := &billingv1.Subscription{
		Id: sub.ID.String(), PlanId: sub.Price.PlanID, PriceId: sub.Price.ID, Status: string(sub.Status),
		CurrentPeriodStart: timestamppb.New(sub.Start), CurrentPeriodEnd: timestamppb.New(sub.End),
		CancelAtPeriodEnd: sub.CancelAtEnd,
	}
	if sub.TrialEnd != nil {
		out.TrialEnd = timestamppb.New(*sub.TrialEnd)
	}
	if sub.NextPriceID != nil {
		out.NextPriceId = *sub.NextPriceID
	}
	return out
}

func changeProto(c Change) (*billingv1.Change, error) {
	total, err := c.Total()
	return &billingv1.Change{
		PriceId: c.To.ID, EffectiveAt: timestamppb.New(c.At), Credit: toMoney(c.Credit),
		Charge: toMoney(c.Charge), Total: toMoney(total), PeriodEnd: timestamppb.New(c.End),
	}, err
}
