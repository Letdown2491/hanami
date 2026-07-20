package dashboard

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/appdata"
	"hanami/internal/peers"
	"hanami/internal/servernames"
)

// serverListEvent builds a BUD-03 kind:10063 user server list (priority-ordered
// `server` tags).
func serverListEvent(servers []string) nostr.Event {
	tags := nostr.Tags{}
	for _, s := range servers {
		tags = append(tags, nostr.Tag{"server", s})
	}
	return nostr.Event{Kind: 10063, Tags: tags}
}

// relayListEvent builds a NIP-65 kind:10002 relay list. hanami uses each relay
// for both read and write, so the marker is omitted.
func relayListEvent(relays []string) nostr.Event {
	tags := nostr.Tags{}
	for _, r := range relays {
		tags = append(tags, nostr.Tag{"r", r})
	}
	return nostr.Event{Kind: 10002, Tags: tags}
}

// applyListAction returns the list with one edit applied: add (append if new),
// remove, or up/down (reorder by one). url identifies the entry.
func applyListAction(list []string, action, target string) []string {
	out := append([]string(nil), list...)
	i := slices.Index(out, target)
	switch action {
	case "add":
		if target != "" && i < 0 {
			out = append(out, target)
		}
	case "remove":
		if i >= 0 {
			out = slices.Delete(out, i, i+1)
		}
	case "up":
		if i > 0 {
			out[i-1], out[i] = out[i], out[i-1]
		}
	case "down":
		if i >= 0 && i < len(out)-1 {
			out[i+1], out[i] = out[i], out[i+1]
		}
	}
	return out
}

// normalizeServer validates + tidies a Blossom server URL (http/https, no
// trailing slash). Returns "" if invalid.
func normalizeServer(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/")
}

// normalizeRelay validates + tidies a relay URL (ws/wss).
func normalizeRelay(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "wss://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") || u.Host == "" {
		return ""
	}
	return strings.TrimRight(raw, "/")
}

// EditServers applies an add/remove/reorder to the Blossom server list and
// republishes kind:10063, then updates the session so the change shows at once.
func (d *Dashboard) EditServers(w http.ResponseWriter, r *http.Request) {
	sess := d.sessions.ForRequest(r)
	if sess == nil || sess.Signer == nil {
		http.Redirect(w, r, "/settings?p=servers", http.StatusSeeOther)
		return
	}
	action := r.PostFormValue("action")
	target := r.PostFormValue("url")
	if action == "add" {
		target = normalizeServer(target)
	}
	next := applyListAction(sess.Servers, action, target)
	if err := d.publish(r.Context(), sess, serverListEvent(next)); err != nil {
		http.Redirect(w, r, "/settings?p=servers&e=publish", http.StatusSeeOther)
		return
	}
	d.sessions.SetServers(sess.Token, next)
	d.invalidateCacheFor(sess.Pubkey)
	http.Redirect(w, r, "/settings?p=servers", http.StatusSeeOther)
}

// EditServerName sets (or clears, with an empty name) a Blossom server's display
// name and republishes the NIP-78 kind:30078 server-names event. Cosmetic and
// per-account: the names follow the npub, and the URLs stay authoritative in
// kind:10063.
func (d *Dashboard) EditServerName(w http.ResponseWriter, r *http.Request) {
	sess := d.sessions.ForRequest(r)
	if sess == nil {
		http.Redirect(w, r, "/settings?p=servers", http.StatusSeeOther)
		return
	}
	next := servernames.Set(d.serverNamesOf(r, sess), r.PostFormValue("url"), r.PostFormValue("name"))
	writeServerNamesCookie(w, next) // local cache, and the source when sync is off
	// With sync off (or no signer to publish) the cookie is the whole story.
	if !d.appdataSyncOn(r) || sess.Signer == nil {
		http.Redirect(w, r, "/settings?p=servers", http.StatusSeeOther)
		return
	}
	// Mirror to the encrypted hanami/server-names record so the names follow the npub.
	ctx := r.Context()
	enc, _ := d.appdataCrypto(ctx, sess)
	ev, err := appdata.Event(appdata.NSServerNames, enc, next)
	if err == nil {
		err = d.publish(ctx, sess, ev)
	}
	if err != nil {
		http.Redirect(w, r, "/settings?p=servers&e=publish", http.StatusSeeOther)
		return
	}
	d.invalidateCacheFor(sess.Pubkey)
	http.Redirect(w, r, "/settings?p=servers", http.StatusSeeOther)
}

// EditRelays applies an add/remove/reorder to the relay list and republishes
// kind:10002. The event goes to the current relays first (so a removed relay
// still receives the update) before the session switches to the new set.
func (d *Dashboard) EditRelays(w http.ResponseWriter, r *http.Request) {
	sess := d.sessions.ForRequest(r)
	if sess == nil || sess.Signer == nil {
		http.Redirect(w, r, "/settings?p=relays", http.StatusSeeOther)
		return
	}
	action := r.PostFormValue("action")
	target := r.PostFormValue("url")
	if action == "add" {
		target = normalizeRelay(target)
	}
	next := applyListAction(sess.Relays, action, target)
	if err := d.publish(r.Context(), sess, relayListEvent(next)); err != nil {
		http.Redirect(w, r, "/settings?p=relays&e=publish", http.StatusSeeOther)
		return
	}
	d.sessions.SetRelays(sess.Token, next)
	http.Redirect(w, r, "/settings?p=relays", http.StatusSeeOther)
}

// EditPeers applies an add/remove/name/backup change to the federation peer
// list. Peers are an instance-level resource (a private backup/browse tier kept
// out of kind:10063), so this is owner-only and persists locally, never to nostr.
func (d *Dashboard) EditPeers(w http.ResponseWriter, r *http.Request) {
	sess := d.sessions.ForRequest(r)
	if sess == nil || !d.cfg.IsOwner(sess.Pubkey) {
		http.Redirect(w, r, "/settings?p=peers", http.StatusSeeOther)
		return
	}
	store := d.cfg.PeerStore()
	if store == nil {
		http.Redirect(w, r, "/settings?p=peers&e=publish", http.StatusSeeOther)
		return
	}
	switch r.PostFormValue("action") {
	case "add":
		// A peer is another instance: its URL (we back up to it) and/or its node
		// npub (we accept its backups). At least one must be valid.
		if k, _ := store.Add(peers.Peer{
			URL:   r.PostFormValue("url"),
			Npub:  r.PostFormValue("npub"),
			Name:  strings.TrimSpace(r.PostFormValue("name")),
			Quota: gbBytes(r.PostFormValue("gb")),
		}); k == "" {
			http.Redirect(w, r, "/settings?p=peers&e=publish", http.StatusSeeOther)
			return
		}
		d.touchPeerStat()       // reflect the new (pending) peer in the live poll at once
		d.kickPeerReplication() // start backing up to the new peer + refresh its status now
	case "edit":
		key := r.PostFormValue("key")
		_ = store.SetName(key, strings.TrimSpace(r.PostFormValue("name")))
		_ = store.SetQuota(key, gbBytes(r.PostFormValue("gb")))
		d.touchPeerStat() // reflect the new label in the live sidebar poll
	case "remove":
		key := r.PostFormValue("key")
		_ = store.Remove(key)
		d.deletePeerStatus(key) // evict cached status + bump the poll version so it drops live
	}
	http.Redirect(w, r, "/settings?p=peers", http.StatusSeeOther)
}

// peerModalData drives the add/edit peer dialog.
type peerModalData struct {
	Edit    bool
	Key     string
	URL     string
	Npub    string
	Name    string
	Host    string
	QuotaGB string
}

// ServePeerModal renders the "add a peer" dialog, or the "edit peer" dialog when
// ?key=<peer key> names an existing UI peer (owner-only).
func (d *Dashboard) ServePeerModal(w http.ResponseWriter, r *http.Request) {
	sess := d.sessions.ForRequest(r)
	if sess == nil || !d.cfg.IsOwner(sess.Pubkey) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	data := peerModalData{}
	if key := r.URL.Query().Get("key"); key != "" {
		for _, p := range d.peerList() {
			if p.Key() == key && !p.Pinned {
				data = peerModalData{
					Edit: true, Key: p.Key(), URL: p.URL, Npub: p.Npub,
					Name: p.Name, Host: hostOf(p.URL), QuotaGB: gbString(p.Quota),
				}
				break
			}
		}
		if !data.Edit { // unknown or pinned key: nothing to edit
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.settings.ExecuteTemplate(w, "peer-modal", data)
}
