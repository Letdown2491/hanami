package dashboard

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"time"

	"hanami/internal/browsersign"
	"hanami/internal/drive"
	"hanami/internal/session"
)

// DriveDump is an owner diagnostic: it logs a condensed view of the decrypted drive tree
// (duplicate names, orphans reparented to root) so a duplicate / misplaced-folder report
// can be diagnosed, without shipping folder names to the client. Self-scoped (a session
// only ever dumps its own drive).
func (d *Dashboard) DriveDump(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	tree, ok := d.loadDriveTree(r.Context(), sess)
	if !ok {
		http.Error(w, "no drive", http.StatusNotFound)
		return
	}
	nodes := tree.Nodes()
	byName := map[string][]string{} // "type:name" -> "id(parent=..)"
	orphans := 0
	for id, n := range nodes {
		byName[string(n.Type)+":"+n.Name] = append(byName[string(n.Type)+":"+n.Name], id+"(parent="+n.Parent+")")
		if n.Parent != "" && n.Parent != drive.Root {
			if p, pok := nodes[n.Parent]; !pok || p.Type != drive.TypeFolder {
				orphans++
				log.Printf("drive-dump: ORPHAN id=%s type=%s name=%q parent=%s(unresolved)->root", id, n.Type, n.Name, n.Parent)
			}
		}
	}
	log.Printf("drive-dump: %d nodes, %d orphans", len(nodes), orphans)
	for k, ids := range byName {
		if len(ids) > 1 {
			log.Printf("drive-dump: DUP %s x%d: %v", k, len(ids), ids)
		}
	}
	_, _ = w.Write([]byte("dumped to server log\n"))
}

// SignerStatus is polled by the reconnect banner while a NIP-07 signer's bridge is
// down. Once the bridge is back (always, for a non-browser signer) it redirects the
// view to reload so the drive/private files appear; otherwise it re-renders the banner
// so the poll continues in place.
func (d *Dashboard) SignerStatus(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	back := backOf(r)
	if d.signerReady(sess) {
		// Signer's up. A legacy/fresh user (no drive key on file) can reload immediately.
		if !d.driveKeyKnownLocally(sess.Pubkey) {
			redirectHelm(w, back)
			return
		}
		// A drive user reloads only once the key has decrypted AND the view is hydrated,
		// otherwise the reloaded page bounces back to the banner (key not ready) or paints
		// an empty grid it then has to hydrate. Polling here drives both: hasDrive loads
		// the key, and startHydrate warms the view in the background until it's ready.
		if d.hasDrive(r.Context(), sess) && d.viewWarm(sess) {
			redirectHelm(w, back)
			return
		}
		d.startHydrate(sess)
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.library.ExecuteTemplate(w, "signer-banner", struct{ ReconnectPollHref string }{
		ReconnectPollHref: "/app/signer-status?back=" + url.QueryEscape(back),
	})
}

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
	sess := d.sessions.ForRequest(r)
	if sess == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), signPollWait)
	defer cancel()
	req, ok := d.signHub.Next(ctx, sess.Pubkey) // only this member's jobs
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
	sess := d.sessions.ForRequest(r)
	if sess == nil {
		http.Error(w, "no session", http.StatusForbidden)
		return
	}
	var res browsersign.Result
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&res); err != nil {
		http.Error(w, "bad result", http.StatusBadRequest)
		return
	}
	d.signHub.Deliver(sess.Pubkey, res) // only for this member's own jobs
	w.WriteHeader(http.StatusOK)
}
