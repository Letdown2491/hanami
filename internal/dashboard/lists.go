package dashboard

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/nbd-wtf/go-nostr"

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
		http.Redirect(w, r, "/settings?p=storage", http.StatusSeeOther)
		return
	}
	action := r.PostFormValue("action")
	target := r.PostFormValue("url")
	if action == "add" {
		target = normalizeServer(target)
	}
	next := applyListAction(sess.Servers, action, target)
	if err := d.publish(r.Context(), sess, serverListEvent(next)); err != nil {
		http.Redirect(w, r, "/settings?p=storage&e=publish", http.StatusSeeOther)
		return
	}
	d.sessions.SetServers(sess.Token, next)
	d.invalidateCacheFor(sess.Pubkey)
	http.Redirect(w, r, "/settings?p=storage", http.StatusSeeOther)
}

// EditServerName sets (or clears, with an empty name) a Blossom server's display
// name and republishes the NIP-78 kind:30078 server-names event. Cosmetic and
// per-account: the names follow the npub, and the URLs stay authoritative in
// kind:10063.
func (d *Dashboard) EditServerName(w http.ResponseWriter, r *http.Request) {
	sess := d.sessions.ForRequest(r)
	if sess == nil || sess.Signer == nil {
		http.Redirect(w, r, "/settings?p=storage", http.StatusSeeOther)
		return
	}
	next := servernames.Set(d.serverNamesOf(r.Context(), sess), r.PostFormValue("url"), r.PostFormValue("name"))
	if err := d.publish(r.Context(), sess, servernames.Event(next)); err != nil {
		http.Redirect(w, r, "/settings?p=storage&e=publish", http.StatusSeeOther)
		return
	}
	d.invalidateCacheFor(sess.Pubkey)
	http.Redirect(w, r, "/settings?p=storage", http.StatusSeeOther)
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
