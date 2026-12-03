package notify

import (
	"context"
	"slices"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	notifyv1 "github.com/dev-marker/pulse/gen/pulse/notify/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// item is one inbox row, as the contract has it.
func item(row pgx.CollectableRow) (*notifyv1.InboxItem, error) {
	var id uuid.UUID
	var at time.Time
	it := &notifyv1.InboxItem{}
	err := row.Scan(&id, &it.Title, &it.Body, &at, &it.Read)
	it.Id, it.CreatedAt = id.String(), timestamppb.New(at)
	return it, err
}

// ListInbox returns the caller's newest items, and how many are unread.
func (h *Handler) ListInbox(
	ctx context.Context, _ *notifyv1.ListInboxRequest,
) (*notifyv1.ListInboxResponse, error) {
	res := &notifyv1.ListInboxResponse{}
	err := h.inTx(ctx, func(tx pgx.Tx, org, user uuid.UUID) error {
		const list = `SELECT id, title, body, created_at, read_at IS NOT NULL FROM inbox
			WHERE tenant_id = $1 AND user_id = $2 ORDER BY id DESC LIMIT 20`
		rows, _ := tx.Query(ctx, list, org, user)
		var err error
		if res.Items, err = pgx.CollectRows(rows, item); err != nil {
			return err
		}
		res.Unread, err = unread(ctx, tx, org, user)
		return err
	})
	return res, err
}

func unread(ctx context.Context, tx pgx.Tx, org, user uuid.UUID) (n int32, err error) {
	const count = `SELECT count(*) FROM inbox WHERE tenant_id = $1 AND user_id = $2 AND read_at IS NULL`
	err = tx.QueryRow(ctx, count, org, user).Scan(&n)
	return n, err
}

// MarkRead marks one of the caller's items read, or all of them.
func (h *Handler) MarkRead(
	ctx context.Context, req *notifyv1.MarkReadRequest,
) (*notifyv1.MarkReadResponse, error) {
	var one *uuid.UUID
	if req.GetId() != "" {
		id, err := uuid.Parse(req.GetId())
		if err != nil {
			return nil, invalid("id must be an inbox item's ID")
		}
		one = &id
	}
	res := &notifyv1.MarkReadResponse{}
	err := h.inTx(ctx, func(tx pgx.Tx, org, user uuid.UUID) error {
		const read = `UPDATE inbox SET read_at = now()
			WHERE tenant_id = $1 AND user_id = $2 AND ($3::uuid IS NULL OR id = $3) AND read_at IS NULL`
		if _, err := tx.Exec(ctx, read, org, user, one); err != nil {
			return err
		}
		var err error
		res.Unread, err = unread(ctx, tx, org, user)
		return err
	})
	return res, err
}

// WatchInbox streams the caller's new items: first the ones after req.After
// that they missed, then each one as it arrives. It ends when ctx does,
// which the kit makes the moment the caller's token expires.
func (h *Handler) WatchInbox(
	ctx context.Context, req *notifyv1.WatchInboxRequest,
	stream *connect.ServerStream[notifyv1.WatchInboxResponse],
) error {
	org, user, err := caller(ctx)
	if err != nil {
		return err
	}
	// Listen first, then look back: an item that lands in between is in both,
	// and sent once.
	live, stop := h.hub.Subscribe(org, user)
	defer stop()
	last := uuid.Nil()
	if req.GetAfter() != "" {
		if last, err = uuid.Parse(req.GetAfter()); err != nil {
			return invalid("after must be an inbox item's ID")
		}
		if last, err = h.missed(ctx, last, stream); err != nil {
			return err
		}
	}
	for {
		select {
		case <-ctx.Done():
			return nil // the token ran out, or the caller left
		case it, ok := <-live:
			if !ok {
				return nil // too slow: the caller comes back for what it missed
			}
			id, _ := uuid.Parse(it.GetId())
			if slices.Compare(id[:], last[:]) <= 0 {
				continue // sent already, from the ones missed
			}
			if err := stream.Send(&notifyv1.WatchInboxResponse{Item: it}); err != nil {
				return err
			}
			last = id
		}
	}
}

// missed sends the caller's items after one they have, oldest first, and
// returns the last one sent.
func (h *Handler) missed(
	ctx context.Context, after uuid.UUID, stream *connect.ServerStream[notifyv1.WatchInboxResponse],
) (uuid.UUID, error) {
	var items []*notifyv1.InboxItem
	err := h.inTx(ctx, func(tx pgx.Tx, org, user uuid.UUID) error {
		const since = `SELECT id, title, body, created_at, read_at IS NOT NULL FROM inbox
			WHERE tenant_id = $1 AND user_id = $2 AND id > $3 ORDER BY id LIMIT 100`
		rows, _ := tx.Query(ctx, since, org, user, after)
		var err error
		items, err = pgx.CollectRows(rows, item)
		return err
	})
	for _, it := range items {
		if err == nil {
			err = stream.Send(&notifyv1.WatchInboxResponse{Item: it})
			after, _ = uuid.Parse(it.GetId())
		}
	}
	return after, err
}

// toInbox puts a delivery into its person's inbox, marks it sent, and tells
// every copy of notify, all in the delivery's own transaction.
func toInbox(ctx context.Context, tx pgx.Tx, d delivery, msg Message) error {
	org, _ := tenant.From(ctx)
	var id uuid.UUID
	var at time.Time
	const add = `INSERT INTO inbox (tenant_id, user_id, notification_id, title, body)
		VALUES ($1, $2, $3, $4, $5) RETURNING id, created_at`
	err := tx.QueryRow(ctx, add, org, d.User, d.Notification, msg.Subject, msg.Text).Scan(&id, &at)
	if err != nil {
		return err
	}
	const done = `UPDATE deliveries SET status = 'sent', attempts = attempts + 1, sent_at = now()
		WHERE id = $1`
	if _, err := tx.Exec(ctx, done, d.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM sends WHERE delivery_id = $1", d.ID); err != nil {
		return err
	}
	return events.Add(ctx, tx, events.InboxAdded, &notifyv1.InboxAdded{
		UserId: d.User.String(), Id: id.String(), Title: msg.Subject, Body: msg.Text,
		CreatedAt: timestamppb.New(at),
	})
}
