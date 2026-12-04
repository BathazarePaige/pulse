package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	auditv1 "github.com/dev-marker/pulse/gen/pulse/audit/v1"
	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	entitlementsv1 "github.com/dev-marker/pulse/gen/pulse/entitlements/v1"
	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
)

// find looks for organizations by name, slug, ID or the owner's address.
// Identity owns organizations, so identity looks.
func (s *Server) find(w http.ResponseWriter, r *http.Request, who Staff) {
	ctx, err := s.as(r.Context(), who)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.clients.Identity.FindOrganizations(ctx,
		&identityv1.FindOrganizationsRequest{Query: r.URL.Query().Get("q")})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, http.StatusOK, res)
}

// tenant is one organization, put together from the services that own each
// part, all asked at once. A part whose service is down or slow is missing,
// and the page shows everything else.
func (s *Server) tenant(w http.ResponseWriter, r *http.Request, who Staff) {
	id := r.PathValue("id")
	ctx, err := s.as(r.Context(), who)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		page    = map[string]json.RawMessage{}
		missing = []string{}
		lost    error
	)
	part := func(name string, ask func() (proto.Message, error)) {
		wg.Go(func() {
			msg, err := ask()
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				s.log.WarnContext(ctx, "admin: part missing", "part", name, "err", err)
				missing = append(missing, name)
				if connect.CodeOf(err) == connect.CodeNotFound && name == "organization" {
					lost = err
				}
				return
			}
			page[name], _ = protojson.MarshalOptions{UseProtoNames: true}.Marshal(msg)
		})
	}
	part("organization", func() (proto.Message, error) {
		return s.clients.Identity.DescribeOrganization(ctx,
			&identityv1.DescribeOrganizationRequest{OrganizationId: id})
	})
	part("billing", func() (proto.Message, error) {
		return s.clients.Billing.DescribeAccount(ctx, &billingv1.DescribeAccountRequest{OrganizationId: id})
	})
	part("trail", func() (proto.Message, error) {
		return s.clients.Audit.ListRecentEntries(ctx,
			&auditv1.ListRecentEntriesRequest{OrganizationId: id, PageSize: 5})
	})
	wg.Wait()
	if lost != nil {
		s.fail(w, r, lost)
		return
	}
	slices.Sort(missing)
	reply(w, http.StatusOK, map[string]any{"parts": page, "missing": missing})
}

// hold suspends an organization, for a reason staff own and must write down.
func (s *Server) hold(w http.ResponseWriter, r *http.Request, who Staff) {
	var in struct{ Kind, Reason string }
	if !read(w, r, &in) {
		return
	}
	s.ask(w, r, who, func(ctx context.Context) (proto.Message, error) {
		return s.clients.Identity.PlaceHold(ctx, &identityv1.PlaceHoldRequest{
			OrganizationId: r.PathValue("id"), Kind: in.Kind, Reason: in.Reason})
	})
}

// lift takes staff's hold off again.
func (s *Server) lift(w http.ResponseWriter, r *http.Request, who Staff) {
	var in struct{ Reason string }
	if !read(w, r, &in) {
		return
	}
	s.ask(w, r, who, func(ctx context.Context) (proto.Message, error) {
		return s.clients.Identity.LiftHold(ctx, &identityv1.LiftHoldRequest{
			OrganizationId: r.PathValue("id"), Kind: r.PathValue("kind"), Reason: in.Reason})
	})
}

// credit gives an organization money we owe it, through billing.
func (s *Server) credit(w http.ResponseWriter, r *http.Request, who Staff) {
	var in struct {
		Amount   int64
		Currency string
		Reason   string
	}
	if !read(w, r, &in) {
		return
	}
	s.ask(w, r, who, func(ctx context.Context) (proto.Message, error) {
		return s.clients.Billing.GrantCredit(ctx, &billingv1.GrantCreditRequest{
			OrganizationId: r.PathValue("id"), Reason: in.Reason,
			Amount: &billingv1.Money{Amount: in.Amount, Currency: in.Currency}})
	})
}

// plan moves an organization to another price, through billing's own change.
func (s *Server) plan(w http.ResponseWriter, r *http.Request, who Staff) {
	var in struct{ Price, Reason string }
	if !read(w, r, &in) {
		return
	}
	s.ask(w, r, who, func(ctx context.Context) (proto.Message, error) {
		return s.clients.Billing.ChangePlan(ctx, &billingv1.ChangePlanRequest{
			OrganizationId: r.PathValue("id"), PriceId: in.Price, Reason: in.Reason})
	})
}

// override gives an organization a value of its own, until a date. Overrides
// are entitlements' calls for a tenant, so this token names one: staff
// permissions, for this organization.
func (s *Server) override(w http.ResponseWriter, r *http.Request, who Staff) {
	o, ok := org(w, r)
	var in struct {
		Key    string
		Value  int64
		Until  time.Time
		Reason string
	}
	if !ok || !read(w, r, &in) {
		return
	}
	ctx, err := s.sign(r.Context(), authn.Claims{
		Tenant: o, Subject: authn.StaffSubject + who.ID.String(), Name: who.Name,
		Permissions: who.Permissions,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.clients.Entitlements.SetOverride(ctx, &entitlementsv1.SetOverrideRequest{
		Key: in.Key, Value: in.Value, Reason: in.Reason, ExpiresAt: timestamppb.New(in.Until)})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, http.StatusOK, res)
}

// flag changes a feature flag for everybody: on or off, and its percentage.
// Who it's always on or off for stays as it is.
func (s *Server) flag(w http.ResponseWriter, r *http.Request, who Staff) {
	var in struct {
		Enabled bool
		Percent int32
		Reason  string
	}
	if !read(w, r, &in) {
		return
	}
	s.ask(w, r, who, func(ctx context.Context) (proto.Message, error) {
		all, err := s.clients.Flags.ListFlags(ctx, &entitlementsv1.ListFlagsRequest{})
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(all.GetFlags(), func(f *entitlementsv1.Flag) bool {
			return f.GetKey() == r.PathValue("key")
		})
		if i < 0 {
			return nil, connect.NewError(connect.CodeNotFound, errNoFlag)
		}
		f := all.GetFlags()[i]
		return s.clients.Flags.SetFlag(ctx, &entitlementsv1.SetFlagRequest{
			Key: f.GetKey(), Enabled: in.Enabled, Percent: in.Percent, AlwaysOn: f.GetAlwaysOn(),
			AlwaysOff: f.GetAlwaysOff(), Reason: in.Reason})
	})
}

// trail is Pulse's own trail: the changes that belong to no organization.
func (s *Server) trail(w http.ResponseWriter, r *http.Request, who Staff) {
	s.ask(w, r, who, func(ctx context.Context) (proto.Message, error) {
		return s.clients.Audit.ListRecentEntries(ctx,
			&auditv1.ListRecentEntriesRequest{OrganizationId: nilID, PageSize: 5})
	})
}

const nilID = "00000000-0000-0000-0000-000000000000"

var errNoFlag = errors.New("no flag has that key")

// ask makes one staff call with the member of staff's token, and answers
// with what came back.
func (s *Server) ask(
	w http.ResponseWriter, r *http.Request, who Staff, call func(context.Context) (proto.Message, error),
) {
	ctx, err := s.as(r.Context(), who)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := call(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, http.StatusOK, res)
}
