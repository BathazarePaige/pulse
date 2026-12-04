package entitlements

import (
	"context"
	"encoding/json"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	entitlementsv1 "github.com/dev-marker/pulse/gen/pulse/entitlements/v1"
	"github.com/dev-marker/pulse/internal/entitlements/db"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// ErrNoFlag is a key no migration has added.
var ErrNoFlag = errors.New("no such flag")

// A FlagChange is what staff want a flag to be from now on, who they are, and why.
type FlagChange struct {
	Key       string
	Enabled   bool
	Percent   int32
	AlwaysOn  []uuid.UUID
	AlwaysOff []uuid.UUID
	By        string
	Reason    string
}

// Flags returns every flag, as it is right now.
func (s *Store) Flags(ctx context.Context) ([]*entitlementsv1.Flag, error) {
	rows, err := s.q.ListFlags(ctx)
	var flags []*entitlementsv1.Flag
	for _, row := range rows {
		flags = append(flags, flagToProto(row))
	}
	return flags, err
}

// SetFlag changes one flag, keeps a record of the change, and tells every
// service, all in one transaction.
func (s *Store) SetFlag(ctx context.Context, c FlagChange) (*entitlementsv1.Flag, error) {
	var flag *entitlementsv1.Flag
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		before, err := q.LockFlag(ctx, c.Key)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoFlag
		}
		if err != nil {
			return err
		}
		after, err := q.SetFlag(ctx, db.SetFlagParams{
			Key: c.Key, Enabled: c.Enabled, Percent: c.Percent, AlwaysOn: c.AlwaysOn, AlwaysOff: c.AlwaysOff,
		})
		if err != nil {
			return err
		}
		err = q.AddFlagChange(ctx, db.AddFlagChangeParams{
			Key: c.Key, Version: after.Version, ChangedBy: c.By, Reason: c.Reason,
			Before: rollout(before), After: rollout(after),
		})
		if err != nil {
			return err
		}
		// A flag belongs to no customer, so the change goes in Pulse's own trail.
		target := audit.Target{Kind: "flag", ID: c.Key, Name: c.Key}
		err = audit.RecordPlatform(ctx, tx, events.EntitlementsAudit, "flag.changed", target,
			audit.Changed("rollout", string(rollout(before)), string(rollout(after))),
			audit.Changed("reason", "", c.Reason))
		if err != nil {
			return err
		}
		flag = flagToProto(after)
		return events.AddPlatform(ctx, tx, events.FlagChanged, flag)
	})
	return flag, err
}

// rollout is the part of a flag that a change can touch, as JSON for the record.
func rollout(f db.Flag) []byte {
	b, _ := json.Marshal(map[string]any{
		"enabled": f.Enabled, "percent": f.Percent, "always_on": f.AlwaysOn, "always_off": f.AlwaysOff,
	})
	return b
}

func flagToProto(f db.Flag) *entitlementsv1.Flag {
	ids := func(orgs []uuid.UUID) []string {
		out := make([]string, len(orgs))
		for i, org := range orgs {
			out[i] = org.String()
		}
		return out
	}
	return &entitlementsv1.Flag{
		Key: f.Key, Description: f.Description, Enabled: f.Enabled, Percent: f.Percent,
		AlwaysOn: ids(f.AlwaysOn), AlwaysOff: ids(f.AlwaysOff),
		Owner: f.Owner, RemoveBy: f.RemoveBy.Time.Format(time.DateOnly), Version: f.Version,
	}
}
