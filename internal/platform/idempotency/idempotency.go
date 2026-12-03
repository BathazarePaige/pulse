// Package idempotency makes a request that creates something safe to retry.
// The caller sends a key with it, and the service that does the work writes
// the key down in the same transaction as the work: both happen, or neither.
// A request with a key we've seen gets the first answer back, and does
// nothing. It's the processed_events idea, for requests from customers.
package idempotency

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
)

// Keep is how long a key counts. A retry comes in seconds or minutes, and a
// day later the same key is a new request.
const Keep = 24 * time.Hour

// ErrReused is a key we've seen with a different request. We never answer
// it with what the first one got: that would be somebody else's result.
var ErrReused = errors.New("this key was used for another request")

// A Request is what a caller asked for once: its key, and a fingerprint of
// everything else it sent.
type Request struct {
	Key         string
	Fingerprint []byte
}

// For is the Request for msg, sent with key. The fingerprint is a hash of the
// message itself, so the same fields in a different order are the same request.
func For(key string, msg proto.Message) Request {
	b, _ := proto.MarshalOptions{Deterministic: true}.Marshal(msg)
	sum := sha256.Sum256(append([]byte(msg.ProtoReflect().Descriptor().FullName()+"\n"), b...))
	return Request{Key: key, Fingerprint: sum[:]}
}

// Once does work at most once for req's key, inside tx: the transaction that
// does the work, with the tenant set, in a database with an idempotency_keys
// table. It returns what work returned, or what it returned the first time,
// and whether this is that replay. Without a key, it just does the work.
func Once[T any](ctx context.Context, tx pgx.Tx, req Request, work func() (T, error)) (T, bool, error) {
	var zero T
	if req.Key == "" {
		got, err := work()
		return got, false, err
	}
	// A key older than a day is forgotten, and so are this tenant's other old ones.
	const forget = `DELETE FROM idempotency_keys
		WHERE tenant_id = current_setting('app.tenant_id')::uuid AND created_at < now() - $1::interval`
	if _, err := tx.Exec(ctx, forget, Keep); err != nil {
		return zero, false, err
	}
	// Claim the key. If another request holds it in a transaction that hasn't
	// ended, Postgres makes us wait here until it has: two at once do the work once.
	const claim = `INSERT INTO idempotency_keys (tenant_id, key, fingerprint)
		VALUES (current_setting('app.tenant_id')::uuid, $1, $2) ON CONFLICT DO NOTHING`
	tag, err := tx.Exec(ctx, claim, req.Key, req.Fingerprint)
	if err != nil {
		return zero, false, err
	}
	if tag.RowsAffected() == 0 {
		return replay[T](ctx, tx, req)
	}
	got, err := work()
	if err != nil {
		return zero, false, err // the key goes with the rollback, so a retry tries again
	}
	answer, err := json.Marshal(got)
	if err != nil {
		return zero, false, err
	}
	const keep = `UPDATE idempotency_keys SET response = $2
		WHERE tenant_id = current_setting('app.tenant_id')::uuid AND key = $1`
	_, err = tx.Exec(ctx, keep, req.Key, answer)
	return got, false, err
}

// replay returns the answer the first request with req's key got, if it was
// the same request.
func replay[T any](ctx context.Context, tx pgx.Tx, req Request) (T, bool, error) {
	var got T
	var fingerprint, answer []byte
	const read = `SELECT fingerprint, response FROM idempotency_keys
		WHERE tenant_id = current_setting('app.tenant_id')::uuid AND key = $1`
	if err := tx.QueryRow(ctx, read, req.Key).Scan(&fingerprint, &answer); err != nil {
		return got, false, err
	}
	if !bytes.Equal(fingerprint, req.Fingerprint) {
		return got, false, ErrReused
	}
	return got, true, json.Unmarshal(answer, &got)
}
