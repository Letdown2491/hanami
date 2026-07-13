package dashboard

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"hanami/internal/browsersign"
	"hanami/internal/session"
)

// signPollWait is how long a poll request blocks before returning empty so the
// browser re-polls (keeps the long-poll connection fresh).
const signPollWait = 25 * time.Second

// usesBrowserSigner reports whether the session signs via the NIP-07 browser
// bridge (so the page should run the signing poll loop).
func usesBrowserSigner(sess *session.Session) bool {
	if sess == nil {
		return false
	}
	_, ok := sess.Signer.(*browsersign.Signer)
	return ok
}

// SignPoll long-polls for the next signing job the daemon needs the browser to
// perform. Authenticated (the authed wrapper gates it), so only the operator's
// browser feeds the signer.
func (d *Dashboard) SignPoll(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), signPollWait)
	defer cancel()
	req, ok := d.signHub.Next(ctx)
	if !ok {
		w.WriteHeader(http.StatusNoContent) // nothing pending; browser re-polls
		return
	}
	w.Header().Set("content-type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(req)
}

// SignResult receives a completed signing job from the browser and routes it to
// the waiting handler.
func (d *Dashboard) SignResult(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}
	var res browsersign.Result
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&res); err != nil {
		http.Error(w, "bad result", http.StatusBadRequest)
		return
	}
	d.signHub.Deliver(res)
	w.WriteHeader(http.StatusOK)
}
