package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	webhooksv1 "github.com/dev-marker/pulse/gen/pulse/webhooks/v1"
)

// SendTest sends one endpoint a webhook.test message, whatever types it
// wants, so a customer can try their receiver without breaking a site.
func (h *Handler) SendTest(
	ctx context.Context, req *webhooksv1.SendTestRequest,
) (*webhooksv1.SendTestResponse, error) {
	note := Note{Note: "a test, sent because somebody asked for one"}
	body, err := json.Marshal(Payload{Type: Test, Timestamp: time.Now().UTC(), Data: note})
	if err != nil {
		return nil, err
	}
	var id uuid.UUID
	err = h.inTx(ctx, func(tx pgx.Tx, org uuid.UUID) error {
		endpoint, err := h.enabled(ctx, tx, org, req.GetId())
		if err != nil {
			return err
		}
		id, err = add(ctx, tx, Test, body, &endpoint)
		return err
	})
	return &webhooksv1.SendTestResponse{MessageId: id.String()}, err
}

// ListMessages is the last fifty messages an endpoint was sent, newest first.
func (h *Handler) ListMessages(
	ctx context.Context, req *webhooksv1.ListMessagesRequest,
) (*webhooksv1.ListMessagesResponse, error) {
	res := &webhooksv1.ListMessagesResponse{}
	err := h.inTx(ctx, func(tx pgx.Tx, org uuid.UUID) error {
		endpoint, err := parse(req.GetEndpointId())
		if err != nil {
			return err
		}
		const list = `SELECT m.id, m.type, m.created_at, d.status, d.attempts
			FROM webhook_deliveries d JOIN webhook_messages m ON m.id = d.message_id
			WHERE d.tenant_id = $1 AND d.endpoint_id = $2
			ORDER BY d.id DESC LIMIT 50`
		rows, _ := tx.Query(ctx, list, org, endpoint)
		var m struct {
			ID       uuid.UUID
			Type     string
			At       time.Time
			Status   string
			Attempts int32
		}
		_, err = pgx.ForEachRow(rows, []any{&m.ID, &m.Type, &m.At, &m.Status, &m.Attempts}, func() error {
			res.Messages = append(res.Messages, &webhooksv1.Message{
				Id: m.ID.String(), Type: m.Type, CreatedAt: timestamppb.New(m.At), Status: m.Status,
				Attempts: m.Attempts,
			})
			return nil
		})
		return err
	})
	return res, err
}

// ListAttempts answers the two questions of a broken integration: what did
// you send me, and what did I answer?
func (h *Handler) ListAttempts(
	ctx context.Context, req *webhooksv1.ListAttemptsRequest,
) (*webhooksv1.ListAttemptsResponse, error) {
	res := &webhooksv1.ListAttemptsResponse{Body: &structpb.Struct{}}
	err := h.inTx(ctx, func(tx pgx.Tx, org uuid.UUID) error {
		delivery, body, err := h.delivery(ctx, tx, org, req.GetEndpointId(), req.GetMessageId())
		if err != nil {
			return err
		}
		if err := protojson.Unmarshal(body, res.Body); err != nil {
			return err
		}
		const list = `SELECT at, coalesce(status_code, 0), took_ms, coalesce(response, ''),
				coalesce(error, '')
			FROM webhook_attempts WHERE tenant_id = $1 AND delivery_id = $2 ORDER BY id`
		rows, _ := tx.Query(ctx, list, org, delivery)
		var at time.Time
		var a webhooksv1.Attempt
		_, err = pgx.ForEachRow(rows, []any{&at, &a.StatusCode, &a.TookMs, &a.Response, &a.Error},
			func() error {
				res.Attempts = append(res.Attempts, &webhooksv1.Attempt{
					At: timestamppb.New(at), StatusCode: a.StatusCode, TookMs: a.TookMs,
					Response: a.Response, Error: a.Error,
				})
				return nil
			})
		return err
	})
	return res, err
}

// Resend sends one message to an endpoint again: the same ID and the same
// body, with a new timestamp and signature. A receiver that has seen the ID
// knows it's the one it has.
func (h *Handler) Resend(
	ctx context.Context, req *webhooksv1.ResendRequest,
) (*webhooksv1.ResendResponse, error) {
	err := h.inTx(ctx, func(tx pgx.Tx, org uuid.UUID) error {
		if _, err := h.enabled(ctx, tx, org, req.GetEndpointId()); err != nil {
			return err
		}
		delivery, _, err := h.delivery(ctx, tx, org, req.GetEndpointId(), req.GetMessageId())
		if err != nil {
			return err
		}
		const again = `WITH d AS (
			UPDATE webhook_deliveries SET status = 'pending', attempts = 0 WHERE id = $1
			RETURNING id, tenant_id, endpoint_id
		)
		INSERT INTO webhook_queue (delivery_id, tenant_id, endpoint_id, due_at)
		SELECT id, tenant_id, endpoint_id, now() FROM d
		ON CONFLICT (delivery_id) DO UPDATE SET due_at = now()`
		_, err = tx.Exec(ctx, again, delivery)
		return err
	})
	return &webhooksv1.ResendResponse{}, err
}

// Recover sends an endpoint again every message that failed since a moment:
// what it missed while it was broken, or turned off.
func (h *Handler) Recover(
	ctx context.Context, req *webhooksv1.RecoverRequest,
) (*webhooksv1.RecoverResponse, error) {
	var n int64
	err := h.inTx(ctx, func(tx pgx.Tx, org uuid.UUID) error {
		endpoint, err := h.enabled(ctx, tx, org, req.GetEndpointId())
		if err != nil {
			return err
		}
		const again = `WITH d AS (
			UPDATE webhook_deliveries SET status = 'pending', attempts = 0
			WHERE tenant_id = $1 AND endpoint_id = $2 AND status = 'failed' AND created_at >= $3
			RETURNING id, tenant_id, endpoint_id
		)
		INSERT INTO webhook_queue (delivery_id, tenant_id, endpoint_id, due_at)
		SELECT id, tenant_id, endpoint_id, now() FROM d ON CONFLICT DO NOTHING`
		tag, err := tx.Exec(ctx, again, org, endpoint, req.GetSince().AsTime())
		n = tag.RowsAffected()
		return err
	})
	return &webhooksv1.RecoverResponse{Messages: int32(n)}, err
}

// enabled is one of the caller's endpoints, and an error unless it's on.
func (h *Handler) enabled(ctx context.Context, tx pgx.Tx, org uuid.UUID, id string) (uuid.UUID, error) {
	endpoint, err := parse(id)
	if err != nil {
		return endpoint, err
	}
	var off *time.Time
	const get = "SELECT disabled_at FROM webhook_endpoints WHERE tenant_id = $1 AND id = $2"
	if err := found(tx.QueryRow(ctx, get, org, endpoint).Scan(&off)); err != nil {
		return endpoint, err
	}
	if off != nil {
		err := errors.New("the endpoint is turned off: turn it on first")
		return endpoint, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return endpoint, nil
}

// delivery finds one message's delivery to one endpoint, and the message's body.
func (h *Handler) delivery(
	ctx context.Context, tx pgx.Tx, org uuid.UUID, endpoint, message string,
) (uuid.UUID, []byte, error) {
	var id uuid.UUID
	var body []byte
	e, err := parse(endpoint)
	if err != nil {
		return id, nil, err
	}
	m, err := parse(message)
	if err != nil {
		return id, nil, err
	}
	const get = `SELECT d.id, m.body FROM webhook_deliveries d JOIN webhook_messages m ON m.id = d.message_id
		WHERE d.tenant_id = $1 AND d.endpoint_id = $2 AND d.message_id = $3`
	err = tx.QueryRow(ctx, get, org, e, m).Scan(&id, &body)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errors.New("the endpoint wasn't sent that message")
		return id, nil, connect.NewError(connect.CodeNotFound, err)
	}
	return id, body, err
}
