package events

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel/trace"

	"github.com/dev-marker/pulse/internal/platform/tenant"
)

const (
	jobAckWait   = 15 * time.Second // silence for this long, and the job goes to another worker
	jobHeartbeat = 5 * time.Second  // how often a worker says it's still on a job
	jobTimeout   = time.Minute      // the most one try of a job gets
	jobTries     = 5                // tries before a job is parked
)

// A JobHandler does the work of one job. Its context has the job's tenant.
// An error means we couldn't do our part, and the job is tried again later.
type JobHandler func(ctx context.Context, e Event) error

// A Worker does the jobs on one subject of the JOBS work queue. Every copy of a
// service shares one durable consumer, so each job goes to exactly one of them.
type Worker struct {
	bus     *Bus
	name    string
	subject string
	atOnce  int
	do      JobHandler
	log     *slog.Logger
}

// NewWorker returns a worker called name, like monitor-checks, that does up to
// atOnce jobs from subject at the same time.
func NewWorker(bus *Bus, name, subject string, atOnce int, do JobHandler, log *slog.Logger) *Worker {
	return &Worker{
		bus: bus, name: name, subject: subject, atOnce: atOnce, do: do,
		log: log.With("worker", name),
	}
}

// Run does jobs until ctx is done, and then waits for the ones it started.
func (w *Worker) Run(ctx context.Context) error {
	defer w.bus.report(jobStream, w.name)()
	for {
		err := w.work(ctx)
		if ctx.Err() != nil {
			return nil
		}
		w.log.WarnContext(ctx, "jobs: worker stopped, starting again", "err", err)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
	}
}

// work asks for a job whenever it has a free slot, and does it in a goroutine.
func (w *Worker) work(ctx context.Context) error {
	if err := w.bus.stream(ctx); err != nil {
		return err
	}
	cons, err := w.bus.js.CreateOrUpdateConsumer(ctx, jobStream, jetstream.ConsumerConfig{
		Durable:       w.name,
		FilterSubject: w.subject,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       jobAckWait,
	})
	if err != nil {
		return err
	}
	slots := make(chan struct{}, w.atOnce)
	var running sync.WaitGroup
	defer running.Wait()
	for {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return nil
		}
		// One job at a time, and only with a free slot: a job never waits in
		// our hands while its ack wait runs out.
		msg, err := cons.Next(jetstream.FetchContext(ctx))
		if err != nil {
			<-slots
			if errors.Is(err, nats.ErrTimeout) {
				continue
			}
			return err
		}
		running.Go(func() {
			defer func() { <-slots }()
			w.deliver(ctx, msg)
		})
	}
}

// Waiting says how many jobs are in the queue that no worker has taken yet.
func (w *Worker) Waiting(ctx context.Context) (int, error) {
	cons, err := w.bus.js.Consumer(ctx, jobStream, w.name)
	if err != nil {
		return 0, err
	}
	info, err := cons.Info(ctx)
	if err != nil {
		return 0, err
	}
	return int(info.NumPending), nil
}

// deliver does one job, and tells JetStream how it went.
func (w *Worker) deliver(ctx context.Context, msg jetstream.Msg) {
	// A job that has started finishes, even when the service is stopping.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jobTimeout)
	defer cancel()
	meta, err := msg.Metadata()
	if err != nil {
		return
	}
	log := w.log.With("seq", meta.Sequence.Stream, "delivery", meta.NumDelivered)
	e, err := decode(msg.Data())
	if err != nil {
		w.park(ctx, log, msg, "can't be read: "+err.Error())
		return
	}
	log = log.With("job", e.ID, "tenant", e.Tenant)
	if meta.NumDelivered > jobTries {
		// The last try never answered: its worker died, or the job killed it.
		w.park(ctx, log, msg, "out of tries, and the last one never answered")
		return
	}

	// A job is where a story starts: a check on its turn, not a request.
	ctx, span := tracer.Start(ctx, w.name+" job", trace.WithNewRoot())
	defer span.End()
	stop := w.heartbeat(ctx, msg)
	err = w.do(tenant.With(ctx, e.Tenant), e)
	stop()
	switch {
	case err == nil:
		_ = msg.Ack()
	case meta.NumDelivered == jobTries:
		w.park(ctx, log, msg, "out of tries: "+err.Error())
	default:
		wait := retryAfter[min(int(meta.NumDelivered), len(retryAfter))-1]
		log.WarnContext(ctx, "jobs: failed, will try again", "in", wait.String(), "err", err)
		_ = msg.NakWithDelay(wait)
	}
}

// heartbeat tells JetStream we're still working on msg, until stop is called.
func (w *Worker) heartbeat(ctx context.Context, msg jetstream.Msg) (stop func()) {
	ctx, stop = context.WithCancel(ctx)
	go func() {
		tick := time.NewTicker(jobHeartbeat)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				_ = msg.InProgress()
			}
		}
	}()
	return stop
}

// What a parked job carries, next to the job itself.
const (
	headerReason = "Pulse-Reason"
	headerTries  = "Pulse-Tries"
)

// park moves a job that we gave up on into DEAD, where a person can find it and
// send it back. Only once it's safe there does the work queue let it go.
func (w *Worker) park(ctx context.Context, log *slog.Logger, msg jetstream.Msg, reason string) {
	meta, _ := msg.Metadata()
	dead := nats.NewMsg("dead." + msg.Subject())
	dead.Data = msg.Data()
	dead.Header.Set(headerReason, reason)
	dead.Header.Set(headerTries, strconv.FormatUint(meta.NumDelivered, 10))
	id := "dead-" + strconv.FormatUint(meta.Sequence.Stream, 10)
	if _, err := w.bus.js.PublishMsg(ctx, dead, jetstream.WithMsgID(id)); err != nil {
		log.WarnContext(ctx, "jobs: can't park, will try again", "err", err)
		_ = msg.NakWithDelay(retryAfter[len(retryAfter)-1])
		return
	}
	log.ErrorContext(ctx, "jobs: parked", "reason", reason)
	_ = msg.Ack()
}
