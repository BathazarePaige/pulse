package gateway

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"time"
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/dev-marker/pulse/api"
	auditv1 "github.com/dev-marker/pulse/gen/pulse/audit/v1"
)

// The audit trail: two operations in the contract, for people and for keys
// with audit:read, and two routes beside it.

func (a *API) ListAuditEntries(
	ctx context.Context, req api.ListAuditEntriesRequestObject,
) (api.ListAuditEntriesResponseObject, error) {
	p := req.Params
	res, err := a.audit.ListEntries(ctx, &auditv1.ListEntriesRequest{
		Actor: value(p.Actor), Action: value(p.Action), Target: value(p.Target),
		From: stamp(p.From), To: stamp(p.To),
		PageSize: int32(value(p.Limit)), PageToken: value(p.Cursor),
	})
	if err != nil {
		return nil, err
	}
	page := api.AuditEntryPage{Entries: []api.AuditEntry{}, NextCursor: some(res.GetNextPageToken())}
	for _, e := range res.GetEntries() {
		page.Entries = append(page.Entries, publicEntry(e))
	}
	return api.ListAuditEntries200JSONResponse{Body: page}, nil
}

// ExportAuditTrail streams the trail as the audit service writes it, a line
// at a time, so a long trail is never all in memory here.
func (a *API) ExportAuditTrail(
	ctx context.Context, req api.ExportAuditTrailRequestObject,
) (api.ExportAuditTrailResponseObject, error) {
	stream, err := a.audit.ExportEntries(ctx, &auditv1.ExportEntriesRequest{
		From: stamp(req.Params.From), To: stamp(req.Params.To),
	})
	if err != nil {
		return nil, err
	}
	// The first line, or the refusal, comes before we promise a 200.
	first := stream.Receive()
	if err := stream.Err(); !first && err != nil {
		stream.Close()
		return nil, err
	}
	r, w := io.Pipe()
	go func() {
		defer stream.Close()
		for ok := first; ok; ok = stream.Receive() {
			if _, err := io.WriteString(w, stream.Msg().GetLine()+"\n"); err != nil {
				return
			}
		}
		w.CloseWithError(stream.Err())
	}()
	return api.ExportAuditTrail200ApplicationxNdjsonResponse{Body: r}, nil
}

// verifyTrail walks the organization's whole trail, for a person signed in.
func (a *API) verifyTrail(w http.ResponseWriter, r *http.Request) {
	res, err := a.audit.VerifyTrail(r.Context(), &auditv1.VerifyTrailRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{
		"intact": res.GetIntact(), "entries": res.GetEntries(), "broken_at": res.GetBrokenAt(),
		"problem": res.GetProblem(), "checkpoints": res.GetCheckpoints(),
	})
}

// auditKeys publishes the public half of every key that signs checkpoints.
// A customer keeps a copy, and checks their exports with it.
func (a *API) auditKeys(w http.ResponseWriter, r *http.Request) {
	res, err := a.audit.ListSigningKeys(r.Context(), &auditv1.ListSigningKeysRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	keys := map[string]string{}
	for _, k := range res.GetKeys() {
		keys[k.GetId()] = base64.StdEncoding.EncodeToString(k.GetPublicKey())
	}
	respond(w, http.StatusOK, map[string]any{"keys": keys})
}

// publicEntry is an entry the way the contract says it.
func publicEntry(e *auditv1.Entry) api.AuditEntry {
	id, _ := uuid.Parse(e.GetId())
	party := func(p *auditv1.Party) api.AuditParty {
		return api.AuditParty{Kind: p.GetKind(), Id: p.GetId(), Name: some(p.GetName())}
	}
	out := api.AuditEntry{
		Seq: e.GetSeq(), Id: id, Time: e.GetTime().AsTime(), Service: e.GetService(),
		Action: e.GetAction(), Actor: party(e.GetActor()), Target: party(e.GetTarget()),
		RequestId: some(e.GetRequestId()), Address: some(e.GetAddress()), Client: some(e.GetClient()),
	}
	if len(e.GetChanges()) > 0 {
		changes := []api.AuditChange{}
		for _, c := range e.GetChanges() {
			change := api.AuditChange{Field: c.GetField(), Before: c.GetBefore(), After: c.GetAfter()}
			changes = append(changes, change)
		}
		out.Changes = &changes
	}
	return out
}

// stamp is an optional time, for a request.
func stamp(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}
