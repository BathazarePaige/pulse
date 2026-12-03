package billing

import (
	"context"
	"errors"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/internal/billing/pay"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// AttachPaymentMethod makes a token the organization's way to pay. The
// organization becomes a customer at the provider the first time.
func (h *Handler) AttachPaymentMethod(
	ctx context.Context, req *billingv1.AttachPaymentMethodRequest,
) (*billingv1.AttachPaymentMethodResponse, error) {
	if req.GetToken() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("a token, please"))
	}
	org, ok := tenant.From(ctx)
	if !ok {
		return nil, coded(tenant.ErrNoTenant)
	}
	account, err := h.store.Account(ctx)
	if errors.Is(err, ErrNoWayToPay) && account.Customer == "" {
		account.Customer, err = h.provider.Customer(ctx, org, "") // opened before onboarding did it
	} else if errors.Is(err, ErrNoWayToPay) {
		err = nil
	}
	if err != nil {
		return nil, coded(err)
	}
	if account.Method, err = h.provider.Attach(ctx, account.Customer, req.GetToken()); err != nil {
		return nil, coded(err)
	}
	if err := h.store.SaveAccount(ctx, account); err != nil {
		return nil, coded(err)
	}
	return &billingv1.AttachPaymentMethodResponse{}, nil
}

// ListInvoices returns the organization's invoices, newest first.
func (h *Handler) ListInvoices(
	ctx context.Context, _ *billingv1.ListInvoicesRequest,
) (*billingv1.ListInvoicesResponse, error) {
	invoices, err := h.store.Invoices(ctx)
	if err != nil {
		return nil, coded(err)
	}
	res := &billingv1.ListInvoicesResponse{}
	for _, inv := range invoices {
		res.Invoices = append(res.Invoices, toInvoice(inv))
	}
	return res, nil
}

// GetInvoice returns one invoice, with its lines.
func (h *Handler) GetInvoice(
	ctx context.Context, req *billingv1.GetInvoiceRequest,
) (*billingv1.GetInvoiceResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, coded(ErrNoInvoice)
	}
	inv, err := h.store.InvoiceByID(ctx, id)
	if err != nil {
		return nil, coded(err)
	}
	return &billingv1.GetInvoiceResponse{Invoice: toInvoice(inv)}, nil
}

// ReceivePaymentEvent checks a webhook's signature, and acts on its event once.
func (h *Handler) ReceivePaymentEvent(
	ctx context.Context, req *billingv1.ReceivePaymentEventRequest,
) (*billingv1.ReceivePaymentEventResponse, error) {
	if req.GetProvider() != "payfake" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("no such provider"))
	}
	e, err := pay.VerifyPayfake(h.secret, req.GetSignature(), req.GetPayload(), time.Now())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	fresh, err := h.store.Received(ctx, e)
	if err != nil {
		return nil, coded(err)
	}
	return &billingv1.ReceivePaymentEventResponse{Duplicate: !fresh}, nil
}

func toInvoice(inv Invoice) *billingv1.Invoice {
	out := &billingv1.Invoice{
		Id: inv.ID.String(), Number: inv.Number, Status: string(inv.Status),
		PeriodStart: timestamppb.New(inv.Start), PeriodEnd: timestamppb.New(inv.End), Total: toMoney(inv.Total),
	}
	for _, l := range inv.Lines {
		out.Lines = append(out.Lines, &billingv1.Line{Description: l.Description, Amount: toMoney(l.Amount)})
	}
	if inv.PaidAt != nil {
		out.PaidAt = timestamppb.New(*inv.PaidAt)
	}
	return out
}
