package gateway

import (
	"io"
	"net/http"
	"time"

	"connectrpc.com/connect"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
)

type line struct {
	Description string `json:"description"`
	amount
}

type invoice struct {
	ID          string     `json:"id"`
	Number      int64      `json:"number"`
	Status      string     `json:"status"`
	PeriodStart time.Time  `json:"period_start"`
	PeriodEnd   time.Time  `json:"period_end"`
	Total       amount     `json:"total"`
	Lines       []line     `json:"lines,omitempty"`
	PaidAt      *time.Time `json:"paid_at,omitempty"`
}

func publicInvoice(in *billingv1.Invoice) invoice {
	out := invoice{
		ID: in.GetId(), Number: in.GetNumber(), Status: in.GetStatus(), Total: publicAmount(in.GetTotal()),
		PeriodStart: in.GetPeriodStart().AsTime(), PeriodEnd: in.GetPeriodEnd().AsTime(),
	}
	for _, l := range in.GetLines() {
		out.Lines = append(out.Lines, line{Description: l.GetDescription(), amount: publicAmount(l.GetAmount())})
	}
	if in.GetPaidAt() != nil {
		paid := in.GetPaidAt().AsTime()
		out.PaidAt = &paid
	}
	return out
}

// paymentMethod is the JSON body with a token from the provider's payment page.
type paymentMethod struct {
	Token string `json:"token"`
}

func (a *API) attachPaymentMethod(w http.ResponseWriter, r *http.Request) {
	var in paymentMethod
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	req := &billingv1.AttachPaymentMethodRequest{Token: in.Token}
	if _, err := a.billing.AttachPaymentMethod(r.Context(), req); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) listInvoices(w http.ResponseWriter, r *http.Request) {
	res, err := a.billing.ListInvoices(r.Context(), &billingv1.ListInvoicesRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	invoices := make([]invoice, 0, len(res.GetInvoices()))
	for _, inv := range res.GetInvoices() {
		invoices = append(invoices, publicInvoice(inv))
	}
	respond(w, http.StatusOK, map[string]any{"invoices": invoices})
}

func (a *API) getInvoice(w http.ResponseWriter, r *http.Request) {
	req := &billingv1.GetInvoiceRequest{Id: r.PathValue("id")}
	res, err := a.billing.GetInvoice(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, publicInvoice(res.GetInvoice()))
}

// paymentEvent hands a webhook from payfake to billing, byte for byte. There's
// no session: the signature is the authentication, and billing, which holds
// the secret, is the one that checks it.
func (a *API) paymentEvent(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	res, err := a.billing.ReceivePaymentEvent(r.Context(), &billingv1.ReceivePaymentEventRequest{
		Provider: "payfake", Signature: r.Header.Get("Payfake-Signature"), Payload: body,
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, map[string]bool{"duplicate": res.GetDuplicate()})
}
