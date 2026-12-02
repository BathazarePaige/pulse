package gateway

import (
	"net/http"
	"time"

	"connectrpc.com/connect"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
)

// amount is money in the public JSON: a whole number of cents, and the currency.
type amount struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

func publicAmount(m *billingv1.Money) amount {
	return amount{Amount: m.GetAmount(), Currency: m.GetCurrency()}
}

type price struct {
	ID       string `json:"id"`
	Interval string `json:"interval"`
	amount
}

type plan struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Prices []price `json:"prices"`
}

type subscription struct {
	ID                string     `json:"id"`
	Plan              string     `json:"plan"`
	Price             string     `json:"price"`
	Status            string     `json:"status"`
	PeriodStart       time.Time  `json:"current_period_start"`
	PeriodEnd         time.Time  `json:"current_period_end"`
	TrialEnd          *time.Time `json:"trial_end,omitempty"`
	CancelAtPeriodEnd bool       `json:"cancel_at_period_end"`
	NextPrice         string     `json:"next_price,omitempty"`
}

func publicSubscription(s *billingv1.Subscription) subscription {
	out := subscription{
		ID: s.GetId(), Plan: s.GetPlanId(), Price: s.GetPriceId(), Status: s.GetStatus(),
		PeriodStart: s.GetCurrentPeriodStart().AsTime(), PeriodEnd: s.GetCurrentPeriodEnd().AsTime(),
		CancelAtPeriodEnd: s.GetCancelAtPeriodEnd(), NextPrice: s.GetNextPriceId(),
	}
	if s.GetTrialEnd() != nil {
		end := s.GetTrialEnd().AsTime()
		out.TrialEnd = &end
	}
	return out
}

type change struct {
	Price       string    `json:"price"`
	EffectiveAt time.Time `json:"effective_at"`
	Credit      amount    `json:"credit"`
	Charge      amount    `json:"charge"`
	Total       amount    `json:"total"`
	PeriodEnd   time.Time `json:"period_end"`
}

func publicChange(c *billingv1.Change) change {
	return change{
		Price: c.GetPriceId(), EffectiveAt: c.GetEffectiveAt().AsTime(), Credit: publicAmount(c.GetCredit()),
		Charge: publicAmount(c.GetCharge()), Total: publicAmount(c.GetTotal()),
		PeriodEnd: c.GetPeriodEnd().AsTime(),
	}
}

// newPrice is the JSON body that names the price to move to.
type newPrice struct {
	Price string `json:"price"`
}

func (a *API) listPlans(w http.ResponseWriter, r *http.Request) {
	res, err := a.billing.ListPlans(r.Context(), &billingv1.ListPlansRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	plans := make([]plan, 0, len(res.GetPlans()))
	for _, p := range res.GetPlans() {
		out := plan{ID: p.GetId(), Name: p.GetName()}
		for _, pr := range p.GetPrices() {
			out.Prices = append(out.Prices, price{
				ID: pr.GetId(), Interval: pr.GetInterval(), amount: publicAmount(pr.GetAmount()),
			})
		}
		plans = append(plans, out)
	}
	respond(w, http.StatusOK, map[string]any{"plans": plans})
}

func (a *API) getSubscription(w http.ResponseWriter, r *http.Request) {
	res, err := a.billing.GetSubscription(r.Context(), &billingv1.GetSubscriptionRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, publicSubscription(res.GetSubscription()))
}

func (a *API) startSubscription(w http.ResponseWriter, r *http.Request) {
	res, err := a.billing.StartSubscription(r.Context(), &billingv1.StartSubscriptionRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, publicSubscription(res.GetSubscription()))
}

func (a *API) previewChange(w http.ResponseWriter, r *http.Request) {
	var in newPrice
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	res, err := a.billing.PreviewChange(r.Context(), &billingv1.PreviewChangeRequest{PriceId: in.Price})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, publicChange(res.GetChange()))
}

func (a *API) changePrice(w http.ResponseWriter, r *http.Request) {
	var in newPrice
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	res, err := a.billing.ChangePrice(r.Context(), &billingv1.ChangePriceRequest{PriceId: in.Price})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{
		"subscription": publicSubscription(res.GetSubscription()), "change": publicChange(res.GetChange()),
	})
}

func (a *API) cancelSubscription(w http.ResponseWriter, r *http.Request) {
	res, err := a.billing.CancelSubscription(r.Context(), &billingv1.CancelSubscriptionRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, publicSubscription(res.GetSubscription()))
}

func (a *API) undoCancel(w http.ResponseWriter, r *http.Request) {
	res, err := a.billing.UndoCancel(r.Context(), &billingv1.UndoCancelRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, publicSubscription(res.GetSubscription()))
}
