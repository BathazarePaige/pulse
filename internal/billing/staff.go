package billing

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/money"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// StaffHandler serves billing's StaffService: an organization's account as
// staff see it, and the two things they change by hand. Each call names the
// organization, and the contract asks a staff permission of each.
type StaffHandler struct {
	store *Store
}

// NewStaffHandler returns billing's handler for staff.
func NewStaffHandler(store *Store) *StaffHandler {
	return &StaffHandler{store: store}
}

// DescribeAccount is the subscription, the latest invoices, and the credit left.
func (h *StaffHandler) DescribeAccount(
	ctx context.Context, req *billingv1.DescribeAccountRequest,
) (*billingv1.DescribeAccountResponse, error) {
	ctx, err := inside(ctx, req.GetOrganizationId(), "")
	if err != nil {
		return nil, err
	}
	res := &billingv1.DescribeAccountResponse{}
	sub, err := h.store.Subscription(ctx)
	switch {
	case err == nil:
		res.Subscription = toProto(sub)
	case !errors.Is(err, ErrNotFound):
		return nil, coded(err)
	}
	invoices, err := h.store.Invoices(ctx)
	if err != nil {
		return nil, coded(err)
	}
	for _, inv := range invoices[:min(len(invoices), 3)] {
		res.Invoices = append(res.Invoices, toInvoice(inv))
	}
	credits, err := h.store.Credits(ctx)
	for _, c := range credits {
		res.Credits = append(res.Credits, toCredit(c))
	}
	return res, err
}

// inside is the organization a staff call names, as the tenant of its
// context. A change needs a reason, and it's written beside the change.
func inside(ctx context.Context, id, why string) (context.Context, error) {
	org, err := uuid.Parse(id)
	if err != nil || org == uuid.Nil() {
		return ctx, connect.NewError(connect.CodeInvalidArgument,
			errors.New("organization_id must be an organization's ID"))
	}
	if why = strings.TrimSpace(why); why != "" {
		ctx = audit.Because(ctx, why)
	}
	return tenant.With(ctx, org), nil
}

// GrantCredit gives the organization a credit, for the reason staff give.
func (h *StaffHandler) GrantCredit(
	ctx context.Context, req *billingv1.GrantCreditRequest,
) (*billingv1.GrantCreditResponse, error) {
	ctx, err := inside(ctx, req.GetOrganizationId(), req.GetReason())
	if err != nil {
		return nil, err
	}
	m := money.New(req.GetAmount().GetAmount(), money.Currency(req.GetAmount().GetCurrency()))
	who, _ := authn.From(ctx)
	c, err := h.store.Grant(ctx, m, req.GetReason(), who.Name)
	if errors.Is(err, ErrCredit) {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err != nil {
		return nil, coded(err)
	}
	return &billingv1.GrantCreditResponse{Credit: toCredit(c)}, nil
}

// ChangePlan moves the organization to another price, through the same code
// as its owner's change: the subscription's workflow hears of it from the
// event, and the trail names the member of staff, with their reason.
func (h *StaffHandler) ChangePlan(
	ctx context.Context, req *billingv1.ChangePlanRequest,
) (*billingv1.ChangePlanResponse, error) {
	if strings.TrimSpace(req.GetReason()) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("reason is required"))
	}
	ctx, err := inside(ctx, req.GetOrganizationId(), req.GetReason())
	if err != nil {
		return nil, err
	}
	to, err := h.store.Price(ctx, req.GetPriceId())
	if err != nil {
		return nil, coded(err)
	}
	sub, _, err := h.store.ChangePrice(ctx, to, time.Now().UTC())
	if err != nil {
		return nil, coded(err)
	}
	return &billingv1.ChangePlanResponse{Subscription: toProto(sub)}, nil
}

func toCredit(c Credit) *billingv1.Credit {
	return &billingv1.Credit{
		Id: c.ID.String(), Amount: toMoney(c.Amount), Left: toMoney(c.Left), Reason: c.Reason,
		GrantedBy: c.GrantedBy, GrantedAt: timestamppb.New(c.GrantedAt),
	}
}
