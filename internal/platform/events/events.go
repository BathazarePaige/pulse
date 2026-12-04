// Package events is how Pulse's services tell each other what happened, through
// NATS JetStream. Every service publishes and listens with this one package.
package events

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	eventsv1 "github.com/dev-marker/pulse/gen/pulse/events/v1"
	"github.com/dev-marker/pulse/internal/platform/telemetry"
)

// Every subject in Pulse, in one place: pulse.<service>.<entity>.<event>.
const (
	OrganizationCreated = "pulse.identity.organization.created"
	OrganizationChanged = "pulse.identity.organization.changed" // a move to another state
	MemberJoined        = "pulse.identity.member.joined"
	MemberChanged       = "pulse.identity.member.changed"
	MemberLeft          = "pulse.identity.member.left"
	Members             = "pulse.identity.member.>"       // all three
	AccessStarted       = "pulse.identity.access.started" // staff working inside an organization
	AccessEnded         = "pulse.identity.access.ended"
	Access              = "pulse.identity.access.>" // both
	MonitorDown         = "pulse.monitor.monitor.down"
	MonitorUp           = "pulse.monitor.monitor.up"
	MonitorAlerts       = "pulse.monitor.monitor.>"       // both
	ChecksRecorded      = "pulse.monitor.checks.recorded" // checks of every tenant, in batches

	SubscriptionCreated  = "pulse.billing.subscription.created"
	SubscriptionChanged  = "pulse.billing.subscription.changed"
	SubscriptionCanceled = "pulse.billing.subscription.canceled"
	Subscriptions        = "pulse.billing.subscription.>" // all three
	// Where a subscription stands, said once, for a service that starts listening.
	Standing             = "pulse.billing.standing.announced"
	TrialEnding          = "pulse.billing.trial.ending"
	InvoicePaid          = "pulse.billing.invoice.paid"
	InvoicePaymentFailed = "pulse.billing.invoice.payment_failed"
	Invoices             = "pulse.billing.invoice.>" // both
	AttemptFailed        = "pulse.billing.dunning.attempt_failed"
	MethodAttached       = "pulse.billing.payment_method.attached"
	AccountSuspended     = "pulse.billing.account.suspended"
	AccountRestored      = "pulse.billing.account.restored"
	Accounts             = "pulse.billing.account.>" // both

	EntitlementsChanged = "pulse.entitlements.organization.changed"
	FlagChanged         = "pulse.entitlements.flag.changed" // Pulse's own: no tenant

	MonitorUsage = "pulse.monitor.usage.recorded"
	NotifyUsage  = "pulse.notify.usage.recorded"
	Usage        = "pulse.*.usage.recorded" // every service's
	QuotaReached = "pulse.metering.quota.reached"
	PeriodClosed = "pulse.metering.period.closed"
	InboxAdded   = "pulse.notify.inbox.added"

	IdentityAudit     = "pulse.identity.audit.recorded"
	MonitorAudit      = "pulse.monitor.audit.recorded"
	BillingAudit      = "pulse.billing.audit.recorded"
	NotifyAudit       = "pulse.notify.audit.recorded"
	EntitlementsAudit = "pulse.entitlements.audit.recorded"
	AuditAudit        = "pulse.audit.audit.recorded" // reading the trail is in the trail
	Audit             = "pulse.*.audit.recorded"     // every service's
)

// Every job: jobs.<service>.<what>. A job is work for one worker, and it's
// gone once it's done.
const CheckJob = "jobs.monitor.check"

// The streams. PULSE keeps every event for a month, for whoever listens. JOBS
// is a work queue: a job stays until one worker has done it. DEAD keeps the
// jobs that workers gave up on, until a person looks.
const (
	streamName = "PULSE"
	jobStream  = "JOBS"
	deadStream = "DEAD"
)

// Kept is how long PULSE keeps an event: long enough to replay a bad week.
// For all that time a consumer may be handed an event again.
const Kept = 30 * 24 * time.Hour

var streams = []jetstream.StreamConfig{{
	Name:     streamName,
	Subjects: []string{"pulse.>"},
	Storage:  jetstream.FileStorage,
	// The stream isn't anybody's database.
	MaxAge: Kept,
	// A message with a Nats-Msg-Id the stream saw this recently is dropped.
	Duplicates: 2 * time.Minute,
}, {
	Name:       jobStream,
	Subjects:   []string{"jobs.>"},
	Storage:    jetstream.FileStorage,
	Retention:  jetstream.WorkQueuePolicy,
	MaxAge:     24 * time.Hour, // a job nobody did in a day is no use to anybody
	Duplicates: 2 * time.Minute,
}, {
	Name:       deadStream,
	Subjects:   []string{"dead.>"},
	Storage:    jetstream.FileStorage,
	MaxAge:     30 * 24 * time.Hour,
	Duplicates: 2 * time.Minute,
}}

var errNoNATS = errors.New("events: no connection to NATS right now")

// A Bus is a service's connection to NATS.
type Bus struct {
	nc       *nats.Conn
	js       jetstream.JetStream
	streamed atomic.Bool // the stream is known to exist
}

// Connect returns a Bus for the server at url. It doesn't wait for NATS: a
// service starts without it, and the connection is retried for as long as the
// service runs.
func Connect(url, service string, log *slog.Logger) (*Bus, error) {
	nc, err := nats.Connect(url,
		nats.Name(service),
		nats.RetryOnFailedConnect(true),
		nats.MaxReconnects(-1),
		// While NATS is away, a publish fails at once. Nothing waits in memory.
		nats.ReconnectBufSize(-1),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			log.Warn("nats: disconnected", "err", err)
		}),
		nats.ReconnectHandler(func(*nats.Conn) { log.Info("nats: connected again") }),
	)
	if err != nil {
		return nil, fmt.Errorf("nats: %w", err)
	}
	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("nats: %w", err)
	}
	return &Bus{nc: nc, js: js}, nil
}

// Close sends what's still on its way out, and closes the connection.
func (b *Bus) Close() {
	_ = b.nc.Drain()
}

// Ping returns an error while NATS can't be reached.
func (b *Bus) Ping(ctx context.Context) error {
	return b.nc.FlushWithContext(ctx)
}

// stream makes sure the streams exist. When they're there already, with these
// settings, nothing changes: every service can ask, in any order.
func (b *Bus) stream(ctx context.Context) error {
	if !b.nc.IsConnected() {
		return errNoNATS
	}
	if b.streamed.Load() {
		return nil
	}
	for _, cfg := range streams {
		if _, err := b.js.CreateOrUpdateStream(ctx, cfg); err != nil {
			return err
		}
	}
	b.streamed.Store(true)
	return nil
}

// An Event is one thing that happened, as a publisher wrote it and as a
// consumer gets it.
type Event struct {
	ID      uuid.UUID
	Type    string    // the subject, like pulse.identity.organization.created
	Tenant  uuid.UUID // whose it is
	Time    time.Time // when it happened
	Payload []byte    // the event's own message, as protobuf
	Trace   string    // the trace it was written in, as a W3C traceparent
}

// Decode reads the event's own message into msg.
func (e Event) Decode(msg proto.Message) error {
	return proto.Unmarshal(e.Payload, msg)
}

// encode wraps an event in the envelope that travels on NATS.
func encode(e Event) ([]byte, error) {
	return proto.Marshal(&eventsv1.Envelope{
		Id: e.ID.String(), Type: e.Type, TenantId: e.Tenant.String(),
		Time: timestamppb.New(e.Time), Payload: e.Payload,
	})
}

// decode opens an envelope. One without an ID or without a tenant is refused:
// no handler should ever have to wonder whose event it's holding. The nil
// tenant is Pulse's own, and tenant.InTx keeps it out of every tenant's rows.
func decode(data []byte) (Event, error) {
	var env eventsv1.Envelope
	if err := proto.Unmarshal(data, &env); err != nil {
		return Event{}, fmt.Errorf("events: not an envelope: %w", err)
	}
	id, err := uuid.Parse(env.GetId())
	if err != nil {
		return Event{}, fmt.Errorf("events: event ID: %w", err)
	}
	tenant, err := uuid.Parse(env.GetTenantId())
	if err != nil {
		return Event{}, errors.New("events: an event without a tenant")
	}
	return Event{
		ID: id, Type: env.GetType(), Tenant: tenant,
		Time: env.GetTime().AsTime(), Payload: env.GetPayload(),
	}, nil
}

// Publish sends an event that isn't in an outbox, because what it carries is
// stored already, in a table that is its own outbox: monitor's checks. The
// table keeps the caller's place, and only moves it once this returns nil.
func (b *Bus) Publish(ctx context.Context, e Event) error {
	return b.publish(ctx, e)
}

// publish sends one event to the stream, and waits until JetStream has stored
// it. The event's ID travels as Nats-Msg-Id, so a second publish of the same
// event, inside the stream's window, is dropped.
func (b *Bus) publish(ctx context.Context, e Event) error {
	if err := b.stream(ctx); err != nil {
		return err
	}
	data, err := encode(e)
	if err != nil {
		return err
	}
	msg := &nats.Msg{Subject: e.Type, Data: data, Header: nats.Header{}}
	// An event written inside a trace is published as part of it, and the
	// trace travels in the message's headers, the way it travels over HTTP.
	if e.Trace != "" {
		var span trace.Span
		ctx, span = tracer.Start(telemetry.Resume(ctx, e.Trace), "publish "+e.Type,
			trace.WithSpanKind(trace.SpanKindProducer))
		defer span.End()
		otel.GetTextMapPropagator().Inject(ctx, headers(msg.Header))
	}
	_, err = b.js.PublishMsg(ctx, msg, jetstream.WithMsgID(e.ID.String()))
	return err
}
