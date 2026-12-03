package notify

import (
	"context"
	"sync"
	"uuid"

	notifyv1 "github.com/dev-marker/pulse/gen/pulse/notify/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// A Hub hands new inbox items to the streams this copy of notify holds. A
// person's stream is held by one copy, and their item can be made by any
// other. So every copy watches every item, and pushes the ones it has a
// stream for.
type Hub struct {
	mu      sync.Mutex
	streams map[person]map[chan *notifyv1.InboxItem]struct{}
}

// A person is somebody, in one organization.
type person struct {
	org, user uuid.UUID
}

// NewHub returns a Hub that holds no streams yet.
func NewHub() *Hub {
	return &Hub{streams: map[person]map[chan *notifyv1.InboxItem]struct{}{}}
}

// Run hears every new inbox item, on every copy, until ctx is done.
func (h *Hub) Run(bus *events.Bus) func(context.Context) error {
	return func(ctx context.Context) error {
		return bus.Watch(ctx, events.InboxAdded, h.hear)
	}
}

// hear pushes one item to every stream its person has here.
func (h *Hub) hear(e events.Event) {
	var added notifyv1.InboxAdded
	if err := e.Decode(&added); err != nil {
		return
	}
	user, err := uuid.Parse(added.GetUserId())
	if err != nil {
		return
	}
	item := &notifyv1.InboxItem{
		Id: added.GetId(), Title: added.GetTitle(), Body: added.GetBody(), CreatedAt: added.GetCreatedAt(),
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	who := person{e.Tenant, user}
	for stream := range h.streams[who] {
		select {
		case stream <- item:
		default:
			// A stream that can't keep up is ended. It comes back, and asks
			// for what it missed.
			delete(h.streams[who], stream)
			close(stream)
		}
	}
}

// Subscribe opens a stream of a person's new items. stop closes it.
func (h *Hub) Subscribe(org, user uuid.UUID) (items <-chan *notifyv1.InboxItem, stop func()) {
	stream, who := make(chan *notifyv1.InboxItem, 16), person{org, user}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.streams[who] == nil {
		h.streams[who] = map[chan *notifyv1.InboxItem]struct{}{}
	}
	h.streams[who][stream] = struct{}{}
	return stream, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.streams[who][stream]; ok {
			delete(h.streams[who], stream)
			close(stream)
		}
	}
}
