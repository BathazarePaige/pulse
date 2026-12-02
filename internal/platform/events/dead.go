package events

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// A Parked job is one that its workers gave up on. It waits in DEAD for a person.
type Parked struct {
	Seq      uint64    // its number in DEAD
	Subject  string    // the queue it came from, like jobs.monitor.check
	ParkedAt time.Time // when it was given up on
	Tries    int
	Reason   string
	Event
}

// Parked lists the jobs in DEAD, the oldest first.
func (b *Bus) Parked(ctx context.Context) ([]Parked, error) {
	if err := b.stream(ctx); err != nil {
		return nil, err
	}
	dead, err := b.js.Stream(ctx, deadStream)
	if err != nil {
		return nil, err
	}
	info, err := dead.Info(ctx)
	if err != nil {
		return nil, err
	}
	var parked []Parked
	for seq := info.State.FirstSeq; info.State.Msgs > 0 && seq <= info.State.LastSeq; seq++ {
		msg, err := dead.GetMsg(ctx, seq)
		if errors.Is(err, jetstream.ErrMsgNotFound) {
			continue // replayed already
		}
		if err != nil {
			return nil, err
		}
		p := Parked{
			Seq: seq, Subject: strings.TrimPrefix(msg.Subject, "dead."), ParkedAt: msg.Time,
			Reason: msg.Header.Get(headerReason),
		}
		p.Tries, _ = strconv.Atoi(msg.Header.Get(headerTries))
		p.Event, _ = decode(msg.Data) // one that can't be read is listed all the same
		parked = append(parked, p)
	}
	return parked, nil
}

// Replay sends a parked job back to its queue, as a new delivery with all its
// tries ahead of it, and takes it out of DEAD.
func (b *Bus) Replay(ctx context.Context, seq uint64) error {
	if err := b.stream(ctx); err != nil {
		return err
	}
	dead, err := b.js.Stream(ctx, deadStream)
	if err != nil {
		return err
	}
	msg, err := dead.GetMsg(ctx, seq)
	if err != nil {
		return err
	}
	job := nats.NewMsg(strings.TrimPrefix(msg.Subject, "dead."))
	job.Data = msg.Data
	id := "replay-" + strconv.FormatUint(seq, 10)
	if _, err := b.js.PublishMsg(ctx, job, jetstream.WithMsgID(id)); err != nil {
		return err
	}
	return dead.DeleteMsg(ctx, seq)
}
