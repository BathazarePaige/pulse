package gateway

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"
	"uuid"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/link"
)

// A copy of everything Pulse holds about an organization: asked for by an
// owner, made by a workflow, and downloaded through a link that expires.

// requestExport asks for a new copy. The answer is a 202: it's being made.
func (a *API) requestExport(w http.ResponseWriter, r *http.Request) {
	res, err := a.exports.RequestExport(r.Context(), &identityv1.RequestExportRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	asJSON(w, http.StatusAccepted, res.GetExport())
}

// listExports is the organization's copies, and where each one stands.
func (a *API) listExports(w http.ResponseWriter, r *http.Request) {
	res, err := a.exports.ListExports(r.Context(), &identityv1.ListExportsRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	asJSON(w, http.StatusOK, res)
}

// getExport is where one copy stands.
func (a *API) getExport(w http.ResponseWriter, r *http.Request) {
	req := &identityv1.GetExportRequest{Id: r.PathValue("id")}
	res, err := a.exports.GetExport(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	asJSON(w, http.StatusOK, res.GetExport())
}

// signedLink stops a download whose link we didn't make, or whose time is
// up, before anybody is asked anything.
func (a *API) signedLink(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := uuid.Parse(r.PathValue("id"))
		unix, _ := strconv.ParseInt(r.URL.Query().Get("expires"), 10, 64)
		signature := r.URL.Query().Get("signature")
		err := link.Check(a.linkKey, id, time.Unix(unix, 0), signature, time.Now())
		switch {
		case errors.Is(err, link.ErrExpired):
			answer(w, r, gone, err.Error(), nil)
		case err != nil:
			answer(w, r, forbidden, err.Error(), nil)
		default:
			next(w, r)
		}
	}
}

// download streams a copy from the file store, with its length and its
// hash. Identity says yes or no first, and writes the download in the trail.
func (a *API) download(w http.ResponseWriter, r *http.Request) {
	req := &identityv1.OpenExportRequest{Id: r.PathValue("id")}
	res, err := a.exports.OpenExport(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	f, size, err := a.files.Open(r.Context(), res.GetFile())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	defer f.Close()
	sum, _ := hex.DecodeString(res.GetSha256())
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Length", strconv.FormatInt(size, 10))
	h.Set("Content-Disposition", `attachment; filename="`+res.GetName()+`"`)
	h.Set("Repr-Digest", "sha-256=:"+base64.StdEncoding.EncodeToString(sum)+":")
	// A big copy takes longer than the server's usual thirty seconds to send.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Hour))
	if _, err := io.Copy(w, f); err != nil {
		a.log.WarnContext(r.Context(), "download: cut short", "export", req.GetId(), "err", err)
	}
}
