package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"connectrpc.com/connect"

	notifyv1 "github.com/dev-marker/pulse/gen/pulse/notify/v1"
)

// inboxItem is the public JSON for one item in a person's inbox.
type inboxItem struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	Read      bool      `json:"read"`
}

func publicItem(it *notifyv1.InboxItem) inboxItem {
	return inboxItem{
		ID: it.GetId(), Title: it.GetTitle(), Body: it.GetBody(), CreatedAt: it.GetCreatedAt().AsTime(),
		Read: it.GetRead(),
	}
}

// listInbox answers GET /v1/inbox: the caller's newest items, and how many are unread.
func (a *API) listInbox(w http.ResponseWriter, r *http.Request) {
	res, err := a.notifications.ListInbox(r.Context(), &notifyv1.ListInboxRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	items := []inboxItem{}
	for _, it := range res.GetItems() {
		items = append(items, publicItem(it))
	}
	respond(w, http.StatusOK, map[string]any{"unread": res.GetUnread(), "items": items})
}

// markRead answers POST /v1/inbox/read: {"id": …} marks one item read, and {} all of them.
func (a *API) markRead(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if err := decode(w, r, &body); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	res, err := a.notifications.MarkRead(r.Context(), &notifyv1.MarkReadRequest{Id: body.ID})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, map[string]int32{"unread": res.GetUnread()})
}

// watchInbox answers GET /v1/inbox/stream with server-sent events: the
// caller's new inbox items, as they arrive, for as long as they're listening.
// notify's stream ends when its token does. Then the session is looked up
// again, so a logout or a removal ends this one too, and a new stream picks
// up after the last item sent.
func (a *API) watchInbox(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	// The server's timeouts are for requests that end. This one doesn't.
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprint(w, "retry: 3000\n\n") // a browser that loses us comes back after three seconds
	_ = rc.Flush()

	ctx, last := r.Context(), r.Header.Get("Last-Event-ID")
	for {
		stream, err := a.notifications.WatchInbox(ctx, &notifyv1.WatchInboxRequest{After: last})
		if err != nil {
			a.log.WarnContext(ctx, "inbox stream broke", "err", err)
			return // the browser comes back, with the last ID it has
		}
		for stream.Receive() {
			it := stream.Msg().GetItem()
			data, _ := json.Marshal(publicItem(it))
			fmt.Fprintf(w, "id: %s\nevent: notification\ndata: %s\n\n", it.GetId(), data)
			if err := rc.Flush(); err != nil {
				stream.Close()
				return
			}
			last = it.GetId()
		}
		err = stream.Err()
		stream.Close()
		switch {
		case r.Context().Err() != nil:
			return // they left
		case err != nil:
			a.log.WarnContext(ctx, "inbox stream broke", "err", err)
			return
		}
		// The token ran out. Is the session still good? Then here's a new one.
		if ctx, err = a.session(r); err != nil {
			fmt.Fprint(w, "event: end\ndata: {}\n\n")
			return
		}
	}
}
