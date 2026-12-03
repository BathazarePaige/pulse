// Package audit keeps every organization's audit trail: entries that every
// service records, in a chain of hashes per organization, signed now and then.
package audit

import (
	"context"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	auditv1 "github.com/dev-marker/pulse/gen/pulse/audit/v1"
	"github.com/dev-marker/pulse/internal/audit/chain"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// Store keeps the trails in audit's own database.
type Store struct {
	db     *pgxpool.Pool
	signer *Signer
}

// NewStore returns a store on db, whose checkpoints signer signs and checks.
func NewStore(db *pgxpool.Pool, signer *Signer) *Store {
	return &Store{db: db, signer: signer}
}

// Handle is the consumer of every service's entries: one event becomes one
// entry, in the transaction that marks the event as processed. An event that
// comes twice is skipped before it gets here.
func (s *Store) Handle(ctx context.Context, tx pgx.Tx, e events.Event) error {
	var r auditv1.Recorded
	if err := e.Decode(&r); err != nil {
		return err
	}
	entry := chain.Entry{
		ID: e.ID.String(), Tenant: e.Tenant.String(), Time: e.Time.UTC(),
		Service: strings.Split(e.Type, ".")[1], Action: r.GetAction(),
		Actor: party(r.GetActor()), Target: party(r.GetTarget()), RequestID: r.GetRequestId(),
		Address: r.GetAddress(), Client: r.GetClient(),
	}
	for _, c := range r.GetChanges() {
		change := chain.Change{Field: c.GetField(), Before: c.GetBefore(), After: c.GetAfter()}
		entry.Changes = append(entry.Changes, change)
	}
	return Append(ctx, tx, e.Tenant, entry)
}

func party(p *auditv1.Party) chain.Party {
	return chain.Party{Kind: p.GetKind(), ID: p.GetId(), Name: p.GetName()}
}

// Append adds an entry to the end of its organization's chain, inside tx.
func Append(ctx context.Context, tx pgx.Tx, org uuid.UUID, e chain.Entry) error {
	// An entry that arrives after its organization was erased has no trail to join.
	var erased bool
	const gone = "SELECT EXISTS (SELECT 1 FROM erased_trails WHERE tenant_id = $1)"
	if err := tx.QueryRow(ctx, gone, org).Scan(&erased); err != nil || erased {
		return err
	}
	// The first entry of a trail starts its head, after nothing.
	const start = `INSERT INTO heads (tenant_id, seq, hash) VALUES ($1, 0, $2)
		ON CONFLICT (tenant_id) DO NOTHING`
	if _, err := tx.Exec(ctx, start, org, chain.Genesis); err != nil {
		return err
	}
	// The head is the line: one append at a time holds it, and the next waits.
	var prev chain.Digest
	const lock = `SELECT seq, hash FROM heads WHERE tenant_id = $1 FOR UPDATE`
	if err := tx.QueryRow(ctx, lock, org).Scan(&e.Seq, &prev); err != nil {
		return err
	}
	e.Seq++
	body, err := chain.Encode(e)
	if err != nil {
		return err
	}
	hash := chain.Hash(prev, body)
	const add = `INSERT INTO entries (id, tenant_id, seq, occurred_at, action, actor_id,
			actor_name, target_id, body, prev_hash, hash)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`
	_, err = tx.Exec(ctx, add, e.ID, org, e.Seq, e.Time, e.Action, e.Actor.ID,
		e.Actor.Name, e.Target.ID, body, prev, hash)
	if err != nil {
		return err
	}
	const move = `UPDATE heads SET seq = $2, hash = $3 WHERE tenant_id = $1`
	_, err = tx.Exec(ctx, move, org, e.Seq, hash)
	return err
}

// DB is the store's pool, for tests that write the way the consumer does.
func (s *Store) DB() *pgxpool.Pool {
	return s.db
}
