package notify

import (
	"context"
	"fmt"
	"slices"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	notifyv1 "github.com/dev-marker/pulse/gen/pulse/notify/v1"
)

// GetPreferences returns what the caller hears about, on every channel: what
// they chose, or the default, which is on.
func (h *Handler) GetPreferences(
	ctx context.Context, _ *notifyv1.GetPreferencesRequest,
) (*notifyv1.GetPreferencesResponse, error) {
	res := &notifyv1.GetPreferencesResponse{}
	err := h.inTx(ctx, func(tx pgx.Tx, org, user uuid.UUID) error {
		const chosen = `SELECT topic, channel, enabled FROM preferences
			WHERE tenant_id = $1 AND user_id = $2`
		rows, _ := tx.Query(ctx, chosen, org, user)
		off := map[[2]string]bool{}
		var topic, channel string
		var enabled bool
		_, err := pgx.ForEachRow(rows, []any{&topic, &channel, &enabled}, func() error {
			off[[2]string{topic, channel}] = !enabled
			return nil
		})
		for _, t := range Topics {
			for _, c := range Channels {
				res.Preferences = append(res.Preferences, &notifyv1.Preference{
					Topic: t.Name, Channel: c, Enabled: t.Required || !off[[2]string{t.Name, c}],
					Required: t.Required,
				})
			}
		}
		return err
	})
	return res, err
}

// SetPreference turns one topic on or off, on one channel, for the caller. A
// required topic can't be turned off: we check it here, and not in a client,
// because a client is anybody with curl.
func (h *Handler) SetPreference(
	ctx context.Context, req *notifyv1.SetPreferenceRequest,
) (*notifyv1.SetPreferenceResponse, error) {
	i := slices.IndexFunc(Topics, func(t Topic) bool { return t.Name == req.GetTopic() })
	if i < 0 || !slices.Contains(Channels, req.GetChannel()) {
		return nil, invalid("that isn't a topic and a channel we have")
	}
	topic := Topics[i]
	if topic.Required && !req.GetEnabled() {
		err := fmt.Errorf("%s can't be turned off: it's how we reach you about your account", topic.Name)
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	err := h.inTx(ctx, func(tx pgx.Tx, org, user uuid.UUID) error {
		const set = `INSERT INTO preferences (tenant_id, user_id, topic, channel, enabled)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (tenant_id, user_id, topic, channel) DO UPDATE SET enabled = $5, changed_at = now()`
		_, err := tx.Exec(ctx, set, org, user, topic.Name, req.GetChannel(), req.GetEnabled())
		return err
	})
	if err != nil {
		return nil, err
	}
	return &notifyv1.SetPreferenceResponse{Preference: &notifyv1.Preference{
		Topic: topic.Name, Channel: req.GetChannel(), Enabled: req.GetEnabled(), Required: topic.Required,
	}}, nil
}
