package dashboard

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	khatrublossom "github.com/fiatjaf/khatru/blossom"
	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/blossom"
	"hanami/internal/library"
	"hanami/internal/session"
)

type durabilityData struct {
	Health     durabilitySummary // /list-derived estimate (shown until a scrub verifies)
	Scrub      scrubStatus       // HEAD-verified progress/results
	CanRepair  bool
	Started    bool   // a scrub was just kicked off by this request
	LastRunAgo string // human "3m ago" for the last verified scrub
	Scope      string // view scope (folder/server/kind/search) for the panel's own links
}

// Durability renders the durability panel. When a HEAD-verified scrub has run,
// it shows those (accurate) numbers; otherwise the /list-derived estimate.
func (d *Dashboard) Durability(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	d.renderDurability(w, r, sess, false)
}

// Repair starts a background HEAD-verified scrub + repair (single-flight) and
// immediately re-renders the panel, which then polls for progress.
func (d *Dashboard) Repair(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "repair")
	if !ok {
		return
	}
	started := d.StartScrub(sess, true)
	d.renderDurability(w, r, sess, started)
}

func (d *Dashboard) renderDurability(w http.ResponseWriter, r *http.Request, sess *session.Session, started bool) {
	scrub := d.scrubSnapshot(sess.Pubkey)
	// One source of truth for the numbers: the same overlay-corrected, view-scoped
	// summary the footer shows. After a scrub it reflects the HEAD-verified truth
	// the scan just recorded into the overlay, so there's no separate "verified vs
	// estimate" number to drift.
	sum := d.viewHealth(r.Context(), sess, r)
	ago := ""
	if !scrub.LastRun.IsZero() {
		ago = humanAgo(time.Since(scrub.LastRun))
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.durabilityModal.Execute(w, durabilityData{
		Health: sum, Scrub: scrub, CanRepair: sess.CanUpload(), Started: started, LastRunAgo: ago,
		Scope: scopeQuery(r),
	})
}

// viewHealth is the durability summary the footer and panel show for the current
// view. At true "All Files" (no folder, server, kind, or search filter) it is the
// WHOLE library, so the footer reflects every file across all folders and root,
// not just the loose files the root grid happens to list. Any narrower view (a
// folder, a server, a kind, a search) is scoped to exactly what it shows.
func (d *Dashboard) viewHealth(ctx context.Context, sess *session.Session, r *http.Request) durabilitySummary {
	q := r.URL.Query()
	if q.Get("server") == "" && strings.Trim(q.Get("path"), "/") == "" && q.Get("kind") == "" && q.Get("q") == "" {
		return d.libraryHealth(ctx, sess)
	}
	return d.scopedHealth(ctx, sess, r)
}

// durabilityHref is the full /durability URL carrying the current view's scope. A
// complete URL (rather than "?" + a query fragment) so html/template keeps the
// query intact in the href attribute instead of percent-escaping the "=".
func durabilityHref(r *http.Request) string {
	if s := scopeQuery(r); s != "" {
		return "/durability?" + s
	}
	return "/durability"
}

// scopeQuery is the current view's scope (folder/server/kind/search) as a query
// string, threaded through the durability panel's own poll + repair links so the
// panel stays scoped to where it was opened from.
func scopeQuery(r *http.Request) string {
	v := url.Values{}
	for _, k := range []string{"path", "server", "kind", "q"} {
		if s := r.URL.Query().Get(k); s != "" {
			v.Set(k, s)
		}
	}
	return v.Encode()
}

// scopedHealth is the durability summary for the view r describes (folder, server,
// kind, or search), corrected by the HEAD-verified placement overlay. It is the
// single number the footer and the durability panel both render, so they always
// agree. It mirrors the render's per-item filtering (private ciphertexts excluded,
// search + kind applied), then counts copies via correctedServers, exactly like
// the library view.
func (d *Dashboard) scopedHealth(ctx context.Context, sess *session.Session, r *http.Request) durabilitySummary {
	sum := durabilitySummary{Target: d.redundancyTarget()}
	server := r.URL.Query().Get("server")
	path := ""
	if server == "" {
		path = strings.Trim(r.URL.Query().Get("path"), "/")
	}
	kind := r.URL.Query().Get("kind")
	privateView := kind == privateKind
	if !validKind(kind) && !privateView {
		kind = ""
	}
	pred := blossom.ParseQuery(r.URL.Query().Get("q"))

	folderList, priv, lib := d.cachedView(ctx, sess)
	nameBySha := d.nameMap(ctx, sess, folderList)
	typeBySha := d.typeMap(ctx, sess)
	privateShas := make(map[string]bool, len(priv.Entries))
	for _, e := range priv.Entries {
		privateShas[e.SHA256] = true
	}
	livePlacement := make(map[string]*library.Item, len(lib.Items))
	for i := range lib.Items {
		livePlacement[lib.Items[i].SHA256] = &lib.Items[i]
	}

	pubItems, privEntries := d.scopeItems(sess.Pubkey, folderList, lib, priv, livePlacement, server, path, kind)
	for _, it := range pubItems {
		if privateShas[it.SHA256] {
			continue
		}
		if pred != nil && !pred(blossom.BlobDescriptor{SHA256: it.SHA256, Type: it.Type}) {
			continue
		}
		itemKind, _ := kindAndExt(effType(it.Type, typeBySha[it.SHA256]), nameBySha[it.SHA256])
		if privateView || (kind != "" && itemKind != kind) {
			continue
		}
		copies := len(d.verified.correctedServers(sess.Pubkey, it.SHA256, it.Servers))
		if it.Local {
			copies++
		}
		bump(&sum, healthState(copies, sum.Target))
	}
	for _, e := range privEntries {
		if pred != nil && !pred(blossom.BlobDescriptor{SHA256: e.SHA256, Type: e.Type}) {
			continue
		}
		itemKind, _ := kindAndExt(e.Type, e.Name)
		if !privateView && kind != "" && itemKind != kind {
			continue
		}
		listServers := e.Servers
		local := false
		if lit := livePlacement[e.SHA256]; lit != nil {
			listServers = lit.Servers
			local = lit.Local
		}
		copies := len(d.verified.correctedServers(sess.Pubkey, e.SHA256, listServers))
		if local {
			copies++
		}
		bump(&sum, healthState(copies, sum.Target))
	}
	return sum
}

// SealPoll is the seal line's cheap change-check. It returns 204 (no swap) until a
// durability scrub has finished LATER than the client's last-seen time (?since=),
// then re-renders the sidebar + seal-line counts out of band so a background
// scrub's results appear without a manual reload. Being a bare timestamp compare
// until something changes, it avoids re-hydrating (and re-signing) on every tick.
func (d *Dashboard) SealPoll(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	sc := d.scrubSnapshot(sess.Pubkey)
	if sc.LastRun.IsZero() || sc.LastRun.Unix() <= since {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	d.chromeOOB(w, r, sess) // scope rides in the poll URL's query
}

// humanAgo renders a coarse "just now / 3m ago / 2h ago / 5d ago".
func humanAgo(d time.Duration) string {
	switch {
	case d < 45*time.Second:
		return "just now"
	case d < 90*time.Minute:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 36*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// repairOne tops a single blob up toward target across reachable servers + the
// built-in store, adding copies on the highest-priority servers first, BUD-03
// orders the user's server list most-reliable-first, and `up` preserves that
// order, so the loop fills the best servers before the rest.
//
// it.Servers is the set of copies that COUNT toward the target: the durable
// ones. A copy on a server advertising an imminent Sunset is deliberately left
// out of it.Servers (though it stays in sources), so a blob that's "on 3 servers
// but one is expiring" reads as 2 durable copies and gets topped up before the
// expiring copy drops. sources is every server that holds the blob right now,
// valid to pull bytes from, expiring or not, since it's still serving until it
// expires. Returns true if it added at least one copy.
func (d *Dashboard) repairOne(ctx context.Context, sess *session.Session, it *library.Item, sources, up []string, target int) bool {
	copies := len(it.Servers)
	if it.Local {
		copies++
	}
	if copies >= target {
		return false // already at target on durable copies
	}
	if len(sources) == 0 && !it.Local {
		return false // nothing to source from
	}
	need := target - copies

	// typ is the content-type to stamp on new copies. When the source metadata
	// carried none (e.g. a blob discovered only via folder membership), sniffing
	// the bytes keeps the built-in store from advertising a typeless copy, which
	// would classify as "Other" and lose its preview.
	typ := it.Type

	added := 0
	// Pull into the built-in store first when the user is a member and it isn't
	// already local (in-process, no self-HTTP).
	if added < need && d.cfg.IsMember(sess.Pubkey) && !it.Local {
		if data, err := blossom.FetchBlob(ctx, d.store, sources, it.SHA256); err == nil {
			if typ == "" {
				typ = sniffType(data)
			}
			if err = d.store.Put(ctx, khatrublossom.BlobDescriptor{
				URL: d.cfg.ServiceURL + "/" + it.SHA256, SHA256: it.SHA256,
				Size: len(data), Type: typ, Uploaded: nostr.Now(),
			}, sess.Pubkey, "", data); err == nil {
				added++
			}
		}
	}
	for _, srv := range up {
		if added >= need {
			break
		}
		// Skip servers that already hold it, whether it's a durable copy
		// (it.Servers) or a still-serving expiring one (sources).
		if slices.Contains(it.Servers, srv) || slices.Contains(sources, srv) {
			continue
		}
		// HEAD-verified mirror-or-upload: a bare /mirror 200 doesn't prove the
		// blob landed, so this confirms placement (and uploads if it didn't).
		if err := d.replicateTo(ctx, sess, srv, it.SHA256, typ, sources); err == nil {
			added++
		}
	}
	return added > 0
}

// sniffType detects a blob's content-type from its bytes, returning "" (rather
// than the useless application/octet-stream) when it can't tell, so callers
// don't stamp a misleading generic type.
func sniffType(data []byte) string {
	head := data
	if len(head) > 512 {
		head = head[:512]
	}
	t := http.DetectContentType(head)
	if t == "application/octet-stream" {
		return ""
	}
	return t
}

// libraryHealth is the overlay-corrected durability summary across the WHOLE
// library (every public blob plus every private entry, deduped by hash), for the
// settings overview. Like scopedHealth it trusts HEAD-verified placement, so after
// a scrub it reflects the true copy counts, not the /list estimate.
func (d *Dashboard) libraryHealth(ctx context.Context, sess *session.Session) durabilitySummary {
	sum := durabilitySummary{Target: d.redundancyTarget()}
	_, priv, lib := d.cachedView(ctx, sess)
	live := make(map[string]bool, len(lib.Items))
	for i := range lib.Items {
		it := &lib.Items[i]
		live[it.SHA256] = true
		copies := len(d.verified.correctedServers(sess.Pubkey, it.SHA256, it.Servers))
		if it.Local {
			copies++
		}
		bump(&sum, healthState(copies, sum.Target))
	}
	for _, e := range priv.Entries {
		if live[e.SHA256] {
			continue // its ciphertext already counted via the public listing
		}
		copies := len(d.verified.correctedServers(sess.Pubkey, e.SHA256, e.Servers))
		bump(&sum, healthState(copies, sum.Target))
	}
	return sum
}

func bump(s *durabilitySummary, state string) {
	switch state {
	case healthHealthy:
		s.Healthy++
	case healthAtRisk:
		s.AtRisk++
	case healthCritical:
		s.Critical++
	case healthMissing:
		s.Missing++
	}
}

func trimSlash(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}
