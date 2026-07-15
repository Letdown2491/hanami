package dashboard

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"

	khatrublossom "github.com/fiatjaf/khatru/blossom"
	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/blossom"
	"hanami/internal/library"
	"hanami/internal/privatelist"
	"hanami/internal/session"
)

type durabilityData struct {
	Health     durabilitySummary // /list-derived estimate (shown until a scrub verifies)
	Scrub      scrubStatus       // HEAD-verified progress/results
	CanRepair  bool
	Started    bool   // a scrub was just kicked off by this request
	LastRunAgo string // human "3m ago" for the last verified scrub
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
	var sum durabilitySummary
	if !scrub.Verified {
		_, priv, lib := d.cachedView(r.Context(), sess)
		sum = d.summarize(sess, lib, priv)
	} else {
		sum = durabilitySummary{Target: d.redundancyTarget()}
	}
	ago := ""
	if !scrub.LastRun.IsZero() {
		ago = humanAgo(time.Since(scrub.LastRun))
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.durabilityModal.Execute(w, durabilityData{
		Health: sum, Scrub: scrub, CanRepair: sess.CanUpload(), Started: started, LastRunAgo: ago,
	})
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
			if err = d.store.StoreBlob(ctx, it.SHA256, "", data); err == nil {
				_ = d.store.Keep(ctx, khatrublossom.BlobDescriptor{
					URL: d.cfg.ServiceURL + "/" + it.SHA256, SHA256: it.SHA256,
					Size: len(data), Type: typ, Uploaded: nostr.Now(),
				}, sess.Pubkey)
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

// summarize buckets the whole library (public + private) by health.
func (d *Dashboard) summarize(sess *session.Session, lib library.Library, priv privatelist.PrivateList) durabilitySummary {
	sum := durabilitySummary{Target: d.redundancyTarget()}
	live := map[string]*library.Item{}
	for i := range lib.Items {
		live[lib.Items[i].SHA256] = &lib.Items[i]
		copies := len(lib.Items[i].Servers)
		if lib.Items[i].Local {
			copies++
		}
		bump(&sum, healthState(copies, sum.Target))
	}
	for _, e := range priv.Entries {
		if _, ok := live[e.SHA256]; ok {
			continue // already counted via the library listing
		}
		bump(&sum, healthState(len(e.Servers), sum.Target))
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
