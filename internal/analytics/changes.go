package analytics

import (
	"context"
	"errors"
	"strings"
	"uuid"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// Changes keeps every subscription change billing announces, each one once,
// with what it's worth a month worked out as it's stored. An event that comes
// again, because its ack was lost, is already here and is skipped. A standing
// is kept only for a subscription we know nothing about: it's where that
// history starts, and saying it twice changes nothing.
func (s *Store) Changes(ctx context.Context, batch []events.Event) error {
	ids, subs := make([]uuid.UUID, len(batch)), make([]uuid.UUID, 0, len(batch))
	msgs := make([]*billingv1.SubscriptionChanged, len(batch))
	for i, e := range batch {
		ids[i], msgs[i] = e.ID, new(billingv1.SubscriptionChanged)
		if err := e.Decode(msgs[i]); err != nil {
			s.log.ErrorContext(ctx, "subscriptions: can't read this event", "event", e.ID, "err", err)
			msgs[i] = nil
			continue
		}
		sub, _ := uuid.Parse(msgs[i].GetSubscriptionId())
		subs = append(subs, sub)
	}
	stored, err := s.known(ctx, "event_id", ids)
	if err != nil {
		return err
	}
	known, err := s.known(ctx, "subscription_id", subs)
	if err != nil {
		return err
	}
	insert, err := s.conn.PrepareBatch(ctx, `INSERT INTO subscription_changes (tenant_id, at,
		event_id, subscription_id, kind, status, plan_id, price_id, every, amount, currency, mrr)`)
	if err != nil {
		return err
	}
	defer insert.Close()
	for i, e := range batch {
		m := msgs[i]
		sub, _ := uuid.Parse(m.GetSubscriptionId())
		kind := e.Type[strings.LastIndex(e.Type, ".")+1:]
		switch {
		case m == nil || stored[e.ID]:
			continue
		case m.GetCurrency() == "":
			// From before billing's events carried a price: the standing covers it.
			s.log.WarnContext(ctx, "subscriptions: no price, left to the standing", "event", e.ID)
			continue
		case e.Type == events.Standing && known[sub]:
			continue
		case e.Type == events.Standing:
			kind = "standing"
		}
		stored[e.ID], known[sub] = true, true
		err := insert.Append(e.Tenant, e.Time, e.ID, sub, kind, m.GetStatus(), m.GetPlanId(),
			m.GetPriceId(), m.GetInterval(), m.GetAmount(), m.GetCurrency(),
			Monthly(m.GetStatus(), m.GetInterval(), m.GetAmount()))
		if err != nil {
			return err
		}
	}
	if err := insert.Send(); err != nil {
		return err
	}
	s.log.InfoContext(ctx, "subscriptions: changes stored", "events", len(batch), "rows", insert.Rows())
	return nil
}

// known is which of ids are in column already.
func (s *Store) known(ctx context.Context, column string, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	found := map[uuid.UUID]bool{}
	if len(ids) == 0 {
		return found, nil
	}
	rows, err := s.conn.Query(ctx, "SELECT DISTINCT toString("+column+
		") FROM subscription_changes WHERE "+column+" IN ?", ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		found[uuid.MustParse(id)] = true
	}
	return found, errors.Join(rows.Err(), rows.Close())
}
