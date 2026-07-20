package dashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"hanami/internal/appdata"
	"hanami/internal/session"
)

// pinRef is one pinned favorite: a file (by sha256) or a folder (by its Identifier,
// the stable drive node id in drive mode). Ordered newest-first.
type pinRef struct {
	Kind string `json:"kind"` // "file" | "folder"
	ID   string `json:"id"`
}

// pinsDoc is the hanami/pins payload: the ordered pin list.
type pinsDoc struct {
	Items []pinRef `json:"items"`
}

type appdataPinsEntry struct {
	pins []pinRef
	ok   bool
	at   time.Time
}

const appdataPinsTTL = 60 * time.Second

// pinsCookie is the device-local cache of the pin list (url-encoded JSON), the source
// when sync is off and the instant fallback while hanami/pins hydrates.
const pinsCookie = "hanami_pins"

func readPinsCookie(r *http.Request) []pinRef {
	c, err := r.Cookie(pinsCookie)
	if err != nil {
		return nil
	}
	s, err := url.QueryUnescape(c.Value)
	if err != nil {
		return nil
	}
	var pins []pinRef
	if json.Unmarshal([]byte(s), &pins) != nil {
		return nil
	}
	return pins
}

func writePinsCookie(w http.ResponseWriter, pins []pinRef) {
	b, err := json.Marshal(pins)
	if err != nil {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: pinsCookie, Value: url.QueryEscape(string(b)), Path: "/",
		MaxAge: 365 * 24 * 60 * 60, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

// effectivePins resolves the pin list: the hydrated hanami/pins when sync is on (so
// pins follow your npub), else the local cookie; the cookie is also the instant
// fallback while the pull is cold.
func (d *Dashboard) effectivePins(r *http.Request) []pinRef {
	cookie := readPinsCookie(r)
	if !d.appdataSyncOn(r) {
		return cookie
	}
	sess := d.sessions.ForRequest(r)
	if sess == nil || sess.Signer == nil {
		return cookie
	}
	if pins, ok := d.appdataPinsCached(sess); ok {
		return pins
	}
	return cookie
}

func (d *Dashboard) appdataPinsCached(sess *session.Session) ([]pinRef, bool) {
	d.mu.Lock()
	e, have := d.appdataPins[sess.Pubkey]
	fresh := have && time.Since(e.at) < appdataPinsTTL
	d.mu.Unlock()
	if fresh {
		return e.pins, e.ok
	}
	d.hydratePinsAsync(sess)
	if have {
		return e.pins, e.ok
	}
	return nil, false
}

func (d *Dashboard) hydratePinsAsync(sess *session.Session) {
	d.mu.Lock()
	if d.appdataPinsFetching[sess.Pubkey] {
		d.mu.Unlock()
		return
	}
	d.appdataPinsFetching[sess.Pubkey] = true
	d.mu.Unlock()

	go func() {
		defer func() {
			d.mu.Lock()
			delete(d.appdataPinsFetching, sess.Pubkey)
			d.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, dec := d.appdataCrypto(ctx, sess)
		evs := d.fetchAppData(ctx, sess.Relays, sess.Pubkey, appdata.NSPins)
		pins, ok := []pinRef(nil), false
		if ev := evs[appdata.NSPins]; ev != nil {
			var doc pinsDoc
			if err := appdata.Parse(ev, dec, &doc); err == nil {
				pins, ok = doc.Items, true
			}
		}
		d.mu.Lock()
		d.appdataPins[sess.Pubkey] = appdataPinsEntry{pins: pins, ok: ok, at: time.Now()}
		d.mu.Unlock()
	}()
}

// writePinsSynced writes the pins cookie and, when sync is on, mirrors them to
// hanami/pins: updates the cache immediately (so the change shows this render) and
// publishes in the background.
func (d *Dashboard) writePinsSynced(w http.ResponseWriter, r *http.Request, pins []pinRef) {
	writePinsCookie(w, pins)
	if !d.appdataSyncOn(r) {
		return
	}
	sess := d.sessions.ForRequest(r)
	if sess == nil || sess.Signer == nil {
		return
	}
	d.mu.Lock()
	d.appdataPins[sess.Pubkey] = appdataPinsEntry{pins: pins, ok: true, at: time.Now()}
	d.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		enc, _ := d.appdataCrypto(ctx, sess)
		ev, err := appdata.Event(appdata.NSPins, enc, pinsDoc{Items: pins})
		if err != nil {
			return
		}
		_ = d.publish(ctx, sess, ev)
	}()
}

// TogglePin pins or unpins a file (by sha) or folder (by Identifier), then reloads the
// current view so the Pinned nav item, the Pinned view, and the menu state refresh.
func (d *Dashboard) TogglePin(w http.ResponseWriter, r *http.Request) {
	if _, ok := d.requireSession(w, r); !ok {
		return
	}
	kind, id := r.PostFormValue("kind"), r.PostFormValue("id")
	if (kind != "file" && kind != "folder") || id == "" {
		http.Error(w, "bad pin", http.StatusBadRequest)
		return
	}
	d.writePinsSynced(w, r, togglePin(d.effectivePins(r), kind, id))
	http.Redirect(w, r, backOf(r), http.StatusSeeOther)
}

// isPinned reports whether a (kind, id) is in the pin list.
func isPinned(pins []pinRef, kind, id string) bool {
	for _, p := range pins {
		if p.Kind == kind && p.ID == id {
			return true
		}
	}
	return false
}

// togglePin adds a pin (newest-first) or removes it if already present, returning the
// new list.
func togglePin(pins []pinRef, kind, id string) []pinRef {
	out := make([]pinRef, 0, len(pins)+1)
	found := false
	for _, p := range pins {
		if p.Kind == kind && p.ID == id {
			found = true
			continue // drop it (unpin)
		}
		out = append(out, p)
	}
	if found {
		return out
	}
	return append([]pinRef{{Kind: kind, ID: id}}, out...) // prepend (pin)
}
