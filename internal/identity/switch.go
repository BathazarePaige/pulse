package identity

import (
	"context"
	"errors"
	"uuid"

	"connectrpc.com/connect"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/identity/db"
)

// choiceTTL is how long a login that's in several organizations waits for the
// person to pick one.
const choiceTTL = pendingTTL

// A choice is a password that was right, for somebody in several
// organizations, waiting for them to say which.
type choice struct {
	UserID uuid.UUID `json:"user_id"`
}

// choose answers a login that named no organization, for somebody who's in
// several: their organizations, and a token that proves the password was
// right. Nothing in it is shown before the password is checked.
func (h *AuthHandler) choose(
	ctx context.Context, user User, mine []db.ListMyOrganizationsRow,
) (*identityv1.LogInResponse, error) {
	token, _ := newToken()
	err := h.stash.Put(ctx, stashKey("login:choice", token), choice{UserID: user.ID}, choiceTTL)
	if err != nil {
		return nil, err
	}
	res := &identityv1.LogInResponse{ChoiceToken: token}
	for _, org := range mine {
		res.Choices = append(res.Choices, &identityv1.OrganizationChoice{Name: org.Name, Slug: org.Slug})
	}
	return res, nil
}

// ChooseOrganization finishes a login that named no organization: the choice
// token, once, and the organization the person picked.
func (h *AuthHandler) ChooseOrganization(
	ctx context.Context, req *identityv1.ChooseOrganizationRequest,
) (*identityv1.ChooseOrganizationResponse, error) {
	var c choice
	if err := h.stash.Take(ctx, stashKey("login:choice", req.GetChoiceToken()), &c); err != nil {
		return nil, errBadLogin
	}
	user, err := h.store.User(ctx, c.UserID)
	if err != nil {
		return nil, coded(err)
	}
	orgID, err := h.store.MemberOf(ctx, user.ID, req.GetOrganizationSlug())
	if errors.Is(err, ErrNotFound) {
		return nil, errBadLogin
	}
	if err != nil {
		return nil, err
	}
	session, pending, err := h.finish(ctx, user, orgID, evidence{Via: viaPassword})
	if err != nil {
		return nil, err
	}
	return &identityv1.ChooseOrganizationResponse{Session: session, PendingToken: pending}, nil
}

// errNotYours is the answer to a switch to an organization the person isn't
// in, or that doesn't exist: the same, so nobody learns which.
var errNotYours = connect.NewError(connect.CodeNotFound, errors.New("you're not in that organization"))

// SwitchOrganization trades a session for one in another organization of the
// same person, without asking for the password again. It goes through the
// same door as a login: the organization's own rules decide. One that
// requires single sign-on sends the person to it, whatever got them in here,
// and a second factor this session never passed is asked for now.
func (h *AuthHandler) SwitchOrganization(
	ctx context.Context, req *identityv1.SwitchOrganizationRequest,
) (*identityv1.SwitchOrganizationResponse, error) {
	now, err := h.store.Session(ctx, hashToken(req.GetToken()))
	if err != nil {
		return nil, coded(err)
	}
	orgID, err := h.store.MemberOf(ctx, now.UserID, req.GetOrganizationSlug())
	if errors.Is(err, ErrNotFound) {
		return nil, errNotYours
	}
	if err != nil {
		return nil, err
	}
	user, err := h.store.User(ctx, now.UserID)
	if err != nil {
		return nil, coded(err)
	}
	// A password, or a login at another organization's provider, is not this
	// organization's single sign-on. finish asks it, like every login.
	how := evidence{Via: now.Via, SecondFactor: now.SecondFactor}
	session, pending, err := h.finish(ctx, user, orgID, how)
	if err != nil {
		return nil, err
	}
	// The old session ends with the switch: one person, one session at a time here.
	if session != nil {
		if err := h.store.DeleteSession(ctx, hashToken(req.GetToken())); err != nil {
			return nil, err
		}
	}
	return &identityv1.SwitchOrganizationResponse{Session: session, PendingToken: pending}, nil
}
