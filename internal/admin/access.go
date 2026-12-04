package admin

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/authz"
	"github.com/jackc/pgx/v5"
)

// An Access is a member of staff working inside an organization.
type Access struct {
	ID          uuid.UUID
	Staff       Staff
	Org         uuid.UUID
	Reason      string
	Permissions []string
	Until       time.Time
	EndedAt     *time.Time
}

// ErrNoAccess is an access that doesn't exist, or isn't theirs.
var ErrNoAccess = errors.New("admin: no such access")

// MaxAccess is the longest a member of staff may work inside an account at once.
const MaxAccess = time.Hour

// startAccess lets a member of staff work inside an organization: for a
// reason, for a limited time, and reading what an owner could read, unless
// they ask to write and their role allows it. The organization's trail and
// its owners hear about it before the first call can be made.
func (s *Server) startAccess(w http.ResponseWriter, r *http.Request, who Staff) {
	o, ok := org(w, r)
	var in struct {
		Reason  string
		Minutes int
		Write   bool
	}
	if !ok || !read(w, r, &in) {
		return
	}
	minutes := time.Duration(in.Minutes) * time.Minute
	switch {
	case !slices.Contains(who.Permissions, authz.TenantsAct):
		refuse(w, http.StatusForbidden, "your role can't work inside an account")
		return
	case in.Write && !slices.Contains(who.Permissions, authz.TenantsWrite):
		refuse(w, http.StatusForbidden, "your role can only read inside an account")
		return
	case strings.TrimSpace(in.Reason) == "":
		refuse(w, http.StatusBadRequest, "reason is required: the ticket, and why")
		return
	case minutes <= 0 || minutes > MaxAccess:
		refuse(w, http.StatusBadRequest, "an access lasts a minute to an hour")
		return
	}
	perms := authz.Acting
	if in.Write {
		perms = authz.ActingWrite
	}
	a, err := s.store.Open(r.Context(), who, o, in.Reason, perms, s.now().Add(minutes).UTC())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ctx, err := s.as(r.Context(), who)
	if err == nil {
		_, err = s.clients.Identity.StartAccess(ctx, &identityv1.StartAccessRequest{
			OrganizationId: o.String(), AccessId: a.ID.String(), Reason: a.Reason,
			Until: timestamppb.New(a.Until), Permissions: a.Permissions,
		})
	}
	if err != nil {
		// Nobody works in an account without the customer being able to see it.
		_ = s.store.End(context.WithoutCancel(r.Context()), a.ID)
		s.fail(w, r, err)
		return
	}
	reply(w, http.StatusCreated, map[string]any{"id": a.ID, "until": a.Until, "permissions": a.Permissions})
}

// call makes one of the customer's own calls inside an access, to the
// service that owns it. The token says both things: this organization, and
// this member of staff, by name. The service checks its permissions as it
// would for anybody, so a read-only access is refused a write there.
func (s *Server) call(w http.ResponseWriter, r *http.Request, who Staff) {
	a, ok := s.open(w, r, who)
	if !ok {
		return
	}
	service := r.PathValue("service") // pulse.monitor.v1.MonitorService
	name := strings.Split(service, ".")
	base, known := "", len(name) == 4
	if known {
		base, known = s.clients.Services[name[1]]
	}
	if !known {
		refuse(w, http.StatusNotFound, "no service called "+service)
		return
	}
	token, err := s.signer.Sign(authn.Claims{
		Tenant: a.Org, Subject: authn.StaffSubject + who.ID.String(), Name: who.Name,
		Permissions: a.Permissions, Acting: a.ID.String(),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	if err != nil {
		refuse(w, http.StatusBadRequest, err.Error())
		return
	}
	to := base + "/" + service + "/" + r.PathValue("method")
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, to, bytes.NewReader(body))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer res.Body.Close()
	w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, res.Body)
}

// endAccess ends an access before its time is up.
func (s *Server) endAccess(w http.ResponseWriter, r *http.Request, who Staff) {
	a, ok := s.open(w, r, who)
	if !ok {
		return
	}
	if err := s.end(r.Context(), a, "ended by "+who.Name); err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"id": a.ID, "ended": true})
}

// open is the access a route names, if it's this member of staff's and still on.
func (s *Server) open(w http.ResponseWriter, r *http.Request, who Staff) (Access, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	var a Access
	if err == nil {
		a, err = s.store.Access(r.Context(), id)
	}
	switch {
	case errors.Is(err, ErrNoAccess) || err == nil && a.Staff.ID != who.ID:
		refuse(w, http.StatusNotFound, "no such access")
		return a, false
	case err != nil:
		s.fail(w, r, err)
		return a, false
	case a.EndedAt != nil || !s.now().Before(a.Until):
		at := a.Until.Format(time.TimeOnly) + " UTC"
		refuse(w, http.StatusForbidden, "this access ended at "+at)
		return a, false
	}
	return a, true
}

// end tells the organization's trail and its owners, then closes the access.
func (s *Server) end(ctx context.Context, a Access, why string) error {
	ctx, err := s.as(ctx, a.Staff)
	if err != nil {
		return err
	}
	_, err = s.clients.Identity.EndAccess(ctx, &identityv1.EndAccessRequest{
		OrganizationId: a.Org.String(), AccessId: a.ID.String(), Reason: why,
	})
	if err != nil {
		return err
	}
	return s.store.End(ctx, a.ID)
}

// Ender ends every access whose time has run out, every few seconds, so the
// customer's trail says it's over even when nobody said so.
func (s *Server) Ender(every time.Duration) func(context.Context) error {
	return func(ctx context.Context) error {
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-tick.C:
			}
			overdue, err := s.store.Overdue(ctx, s.now())
			if err != nil {
				s.log.ErrorContext(ctx, "admin: overdue accesses", "err", err)
				continue
			}
			for _, a := range overdue {
				if err := s.end(ctx, a, "its time ran out"); err != nil {
					s.log.WarnContext(ctx, "admin: access not ended yet", "access", a.ID, "err", err)
					continue
				}
				s.log.InfoContext(ctx, "admin: access ended", "access", a.ID, "staff", a.Staff.Email)
			}
		}
	}
}

// Open writes down a new access, and returns it.
func (s *Store) Open(
	ctx context.Context, who Staff, org uuid.UUID, why string, perms []string, until time.Time,
) (Access, error) {
	a := Access{Staff: who, Org: org, Reason: why, Permissions: perms, Until: until}
	const open = `INSERT INTO accesses (staff_id, organization_id, reason, permissions, until)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`
	err := s.db.QueryRow(ctx, open, who.ID, org, why, perms, until).Scan(&a.ID)
	return a, err
}

// Access returns one access, with the member of staff it's for.
func (s *Store) Access(ctx context.Context, id uuid.UUID) (Access, error) {
	rows, err := s.db.Query(ctx, accesses+" WHERE a.id = $1", id)
	if err != nil {
		return Access{}, err
	}
	a, err := pgx.CollectExactlyOneRow(rows, access)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrNoAccess
	}
	return a, err
}

// Overdue returns the accesses whose time has run out and that nobody ended.
func (s *Store) Overdue(ctx context.Context, now time.Time) ([]Access, error) {
	rows, err := s.db.Query(ctx, accesses+" WHERE a.ended_at IS NULL AND a.until <= $1", now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, access)
}

// End writes down that an access is over. Ending it twice changes nothing.
func (s *Store) End(ctx context.Context, id uuid.UUID) error {
	_, err := s.db.Exec(ctx, "UPDATE accesses SET ended_at = now() WHERE id = $1 AND ended_at IS NULL", id)
	return err
}

const accesses = `SELECT a.id, a.organization_id, a.reason, a.permissions, a.until, a.ended_at,
	s.id, s.email, s.name, s.role FROM accesses a JOIN staff s ON s.id = a.staff_id`

func access(row pgx.CollectableRow) (Access, error) {
	var a Access
	err := row.Scan(&a.ID, &a.Org, &a.Reason, &a.Permissions, &a.Until, &a.EndedAt,
		&a.Staff.ID, &a.Staff.Email, &a.Staff.Name, &a.Staff.Role)
	a.Staff.Permissions, _ = authz.StaffRole(a.Staff.Role)
	return a, err
}
