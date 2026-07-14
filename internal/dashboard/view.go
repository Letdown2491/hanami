package dashboard

import (
	"bytes"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"hanami/internal/blossom"
)

// Blank clears the modal (helm swaps this empty body into #modal).
func (d *Dashboard) Blank(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }

// Blob is the full-size privacy proxy: hanami fetches the blob (local store
// first, else healing across the session's servers) and streams it back with
// Range support, so the browser never contacts a remote host. Used for the
// modal media preview and for click-to-open.
func (d *Dashboard) Blob(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	sha := strings.ToLower(r.URL.Query().Get("sha"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	data, err := blossom.FetchBlob(r.Context(), d.store, sess.Servers, sha)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	// Repair-on-read: opening a file is a chance to quietly top up its replicas
	// (once per sha per session). Runs in the background so it never delays the
	// response.
	go d.repairOnRead(sess, sha, "")
	w.Header().Set("cache-control", "private, max-age=3600")
	serveBlobSafely(w, r, sha, data)
}

// serveBlobSafely streams a proxied blob with a content-type the browser can't
// be tricked into running as script. Only a media allowlist (image/video/audio/
// pdf) is served inline with its real type; everything else, HTML, SVG,
// unknown, is forced to application/octet-stream + attachment so it downloads
// instead of executing on the hanami origin. Range still works for media.
func serveBlobSafely(w http.ResponseWriter, r *http.Request, name string, data []byte) {
	ctype, attach := safeContentType(data)
	w.Header().Set("content-type", ctype)
	if attach {
		w.Header().Set("content-disposition", "attachment")
	}
	// Content-Type is pre-set, so ServeContent won't sniff; it still honours Range.
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

// safeContentType decides how a proxied blob may be served. It returns the real
// sniffed type for inline-safe media, or (application/octet-stream, attachment)
// for anything scriptable or unknown. SVG is deliberately excluded, it can carry
// scripts, and Go's sniffer reports HTML/SVG/XML as text, which falls through to
// the download branch.
func safeContentType(data []byte) (ctype string, attachment bool) {
	sniffed := http.DetectContentType(data)
	base := sniffed
	if i := strings.IndexByte(base, ';'); i >= 0 {
		base = base[:i]
	}
	base = strings.ToLower(strings.TrimSpace(base))
	switch {
	case strings.HasPrefix(base, "image/") && base != "image/svg+xml":
		return sniffed, false
	case strings.HasPrefix(base, "video/"), strings.HasPrefix(base, "audio/"):
		return sniffed, false
	case base == "application/pdf":
		return "application/pdf", false
	default:
		return "application/octet-stream", true
	}
}

// Download serves a blob as an attachment named by its real filename (from the
// folder hints) rather than the bare sha.
func (d *Dashboard) Download(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	sha := strings.ToLower(r.URL.Query().Get("sha"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	folderList, _, _ := d.cachedView(r.Context(), sess)
	name := d.nameMap(r.Context(), sess, folderList)[sha]
	if name == "" {
		name = sha
	}
	data, err := blossom.FetchBlob(r.Context(), d.store, sess.Servers, sha)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("content-disposition", fmt.Sprintf("attachment; filename=%q", name))
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

type viewData struct {
	Name       string
	Sha        string
	Size       string
	Type       string
	Dim        string // "WxH" for images, from the file's kind:3006x metadata
	Where      string
	Locations  []fileLocation // one copyable content-addressed URL per server holding the blob
	BlossomURI string         // BUD-10 blossom: URI, resolves across servers, not pinned to one
	MediaURL   string
	MediaKind  string // image|video|audio|other
	Private    bool
	CanWrite   bool
}

// fileLocation is one server that holds the blob, with a directly-fetchable
// content-addressed URL a human can copy or open.
type fileLocation struct {
	Label string // "This server", or the remote host
	URL   string
}

// requestOrigin is the scheme://host the current request arrived on, i.e. the
// address this user is actually reaching the instance at. Used for the built-in
// server's copyable link so it always works from where they're browsing (and is
// the public domain behind a TLS proxy), rather than a possibly-stale or
// loopback service_url.
func (d *Dashboard) requestOrigin(r *http.Request) string {
	scheme := "http"
	if d.requestIsHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// blossomURI builds a BUD-10 `blossom:` reference: the hash + discovery hints
// (author pubkey, server hosts, size). Unlike a direct URL it isn't pinned to a
// single server, a Blossom-aware client resolves it across the author's servers
// (BUD-03), so the share survives any one server dropping the blob.
func blossomURI(sha, name, pubkey string, size int64, servers []string, local bool, serviceURL string) string {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	if ext == "" || len(ext) > 5 {
		ext = "bin"
	}
	q := make([]string, 0, 4)
	if pubkey != "" {
		q = append(q, "as="+pubkey)
	}
	seen := map[string]bool{}
	addHost := func(raw string) {
		h := hostOf(raw)
		if h == "" || seen[h] || isLoopbackHost(h) {
			return // a loopback hint can never help a remote recipient
		}
		seen[h] = true
		q = append(q, "xs="+h)
	}
	if local {
		addHost(serviceURL)
	}
	for _, s := range servers {
		addHost(s)
	}
	if size > 0 {
		q = append(q, "sz="+strconv.FormatInt(size, 10))
	}
	uri := "blossom:" + sha + "." + ext
	if len(q) > 0 {
		uri += "?" + strings.Join(q, "&")
	}
	return uri
}

// isLoopbackHost reports whether a host[:port] is a loopback/localhost address,
// which is useless as a share hint (or a single-label internal name).
func isLoopbackHost(hostport string) bool {
	h := hostport
	if i := strings.LastIndex(h, ":"); i >= 0 && !strings.Contains(h, "]") {
		h = h[:i] // strip :port (but leave IPv6 in brackets)
	}
	h = strings.Trim(h, "[]")
	return h == "localhost" || h == "::1" || strings.HasPrefix(h, "127.") || !strings.Contains(h, ".")
}

// View renders the file-details modal fragment (metadata + media preview),
// swapped into #modal by helm. Pure hypermedia, the × and backdrop clear it.
func (d *Dashboard) View(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	sha := strings.ToLower(r.URL.Query().Get("sha"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	folderList, priv, lib := d.cachedView(r.Context(), sess)
	name := d.nameMap(r.Context(), sess, folderList)[sha]

	var size int64
	var typ, dim string
	var servers []string
	var local, private bool
	found := false
	for _, it := range lib.Items {
		if it.SHA256 == sha {
			size, typ, servers, local, found = it.Size, it.Type, it.Servers, it.Local, true
			break
		}
	}
	if !found {
		for _, e := range priv.Entries {
			if e.SHA256 == sha {
				private, typ, dim = true, e.Type, e.Dim
				if e.Size != nil {
					size = *e.Size
				}
				if name == "" {
					name = e.Name
				}
				found = true
				break
			}
		}
	}
	if !private {
		pm := d.publicMeta(r.Context(), sess)[sha] // public files carry dim + type on kind:30065
		dim = pm.Dim
		if typ == "" {
			typ = pm.Type // a server that doesn't report a content-type still classifies right
		}
	}
	if name == "" {
		name = short(sha)
	}

	mediaURL := "/blob?sha=" + sha
	// A copyable content-addressed URL for every server that holds the blob, so
	// the user can grab whichever they want (a public remote is often the best
	// share link). Private files expose none: the raw blob is ciphertext.
	var locations []fileLocation
	if private {
		mediaURL = "/app/private-blob?sha=" + sha
	} else {
		if local {
			// Prefer service_url when it's a real public URL; fall back to the
			// origin this request arrived on when service_url is loopback or
			// misconfigured, so the built-in link is always reachable.
			base := strings.TrimRight(d.cfg.ServiceURL, "/")
			if base == "" || isLoopbackHost(hostOf(d.cfg.ServiceURL)) {
				base = d.requestOrigin(r)
			}
			locations = append(locations, fileLocation{Label: "This server", URL: base + "/" + sha})
		}
		for _, s := range servers {
			locations = append(locations, fileLocation{Label: hostOf(s), URL: strings.TrimRight(s, "/") + "/" + sha})
		}
	}

	kind, _ := kindAndExt(typ, name)
	mediaKind := "other"
	switch kind {
	case "image", "video", "audio":
		mediaKind = kind
	}
	// PDFs render inline via the browser's own viewer (served through the proxy).
	if typ == "application/pdf" || strings.HasSuffix(strings.ToLower(name), ".pdf") {
		mediaKind = "pdf"
	}
	// Text/markdown/code render inline via the sandboxed /textview reader, which
	// decrypts private files in-place (nsec never involved) and proxies public
	// ones, so the browser never contacts a remote host either way.
	if mediaKind == "other" && isTextPreviewable(typ, name) {
		mediaKind = "text"
	}

	where := "local"
	if !local && len(servers) > 0 {
		where = fmt.Sprintf("%d server%s", len(servers), plural(len(servers)))
	}
	if private {
		where = "private"
	}

	bURI := ""
	if !private {
		bURI = blossomURI(sha, name, sess.Pubkey, size, servers, local, d.cfg.ServiceURL)
	}

	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.viewModal.Execute(w, viewData{
		Name:       name,
		Sha:        sha,
		Size:       humanBytes(size),
		Type:       orDash(typ),
		Dim:        dim,
		Where:      where,
		Locations:  locations,
		BlossomURI: bURI,
		MediaURL:   mediaURL,
		MediaKind:  mediaKind,
		Private:    private,
		CanWrite:   sess.CanUpload() || d.cfg.IsMember(sess.Pubkey),
	})
}
