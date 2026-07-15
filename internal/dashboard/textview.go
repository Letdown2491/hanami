package dashboard

import (
	"html"
	"net/http"
	"path"
	"strings"

	"hanami/internal/blossom"
	"hanami/internal/markdown"
)

// textPreviewMax caps how much of a text file we render inline, enough to read,
// bounded so a giant log can't bloat the modal.
const textPreviewMax = 512 << 10 // 512 KiB

// textExts are extensions we treat as previewable text when a server labels the
// blob as octet-stream (content-addressed storage often loses the real type).
var textExts = map[string]bool{
	"txt": true, "md": true, "markdown": true, "json": true, "yaml": true, "yml": true,
	"toml": true, "csv": true, "log": true, "ini": true, "conf": true, "env": true,
	"sh": true, "go": true, "js": true, "ts": true, "py": true, "rs": true, "c": true,
	"h": true, "cpp": true, "java": true, "rb": true, "php": true, "html": true,
	"css": true, "sql": true, "xml": true,
}

// isTextPreviewable reports whether a blob should get the inline text/markdown
// viewer, by MIME type or a known text extension.
func isTextPreviewable(mime, name string) bool {
	m := strings.ToLower(mime)
	if strings.HasPrefix(m, "text/") || m == "application/json" || m == "application/xml" {
		return true
	}
	return textExts[strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))]
}

func isMarkdown(name string) bool {
	e := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	return e == "md" || e == "markdown"
}

// TextView renders a text/markdown blob as a self-contained, theme-aware,
// sandboxed HTML document for the file-preview iframe. It fetches the blob
// through the privacy proxy (local store → heal across the user's servers), so
// the browser never contacts a remote host. Private files are decrypted in-place
// with their per-file key (nsec never involved). Markdown is rendered; everything
// else is shown as escaped monospace.
func (d *Dashboard) TextView(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	sha := strings.ToLower(r.URL.Query().Get("sha"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	folderList, priv, _ := d.cachedView(r.Context(), sess)
	name := d.nameMap(r.Context(), sess, folderList)[sha]

	// Private (encrypted) file: fetch + decrypt in-place. Public: fetch as-is.
	var data []byte
	var err error
	if entry := findPrivateEntry(priv, sha); entry != nil {
		if name == "" {
			name = entry.Name
		}
		data, err = d.privatePlaintext(r.Context(), sess, entry)
	} else {
		data, err = blossom.FetchBlob(r.Context(), d.store, sess.Servers, sha, sess.Signer)
	}
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	truncated := false
	if len(data) > textPreviewMax {
		data = data[:textPreviewMax]
		truncated = true
	}

	var body strings.Builder
	if isMarkdown(name) {
		body.WriteString(`<div class="md-body">`)
		body.WriteString(markdown.ToHTML(string(data)))
		body.WriteString(`</div>`)
	} else {
		body.WriteString(`<pre class="txt">`)
		body.WriteString(html.EscapeString(string(data)))
		body.WriteString(`</pre>`)
	}
	if truncated {
		body.WriteString(`<div class="txt-more">Preview truncated, download the file for the rest.</div>`)
	}

	w.Header().Set("content-type", "text/html; charset=utf-8")
	w.Header().Set("cache-control", "private, max-age=3600")
	w.Header().Set("content-security-policy", "default-src 'none'; style-src 'unsafe-inline'")
	_, _ = w.Write([]byte(textDocHead + body.String() + textDocTail))
}

// textDocHead/textDocTail wrap the rendered content in a minimal themed page.
// Self-contained (inline CSS, no external refs) so it renders inside a fully
// sandboxed iframe and honours the viewer's light/dark preference.
const textDocHead = `<!doctype html><html><head><meta charset="utf-8">` +
	`<meta name="viewport" content="width=device-width, initial-scale=1">` +
	`<style>
:root{color-scheme:light dark}
html{--bg:#faf8f4;--fg:#2b2a27;--mut:#6b6862;--line:#e5e0d8;--acc:#b5502e;--code:#f0ece4}
@media (prefers-color-scheme:dark){html{--bg:#1c1b19;--fg:#e7e3da;--mut:#9a958c;--line:#33312d;--acc:#e0774f;--code:#26241f}}
*{box-sizing:border-box}
body{margin:0;padding:1.1rem 1.3rem;background:var(--bg);color:var(--fg);
  font:15px/1.65 ui-sans-serif,-apple-system,Segoe UI,Roboto,sans-serif;-webkit-text-size-adjust:100%}
pre.txt{margin:0;white-space:pre-wrap;word-break:break-word;
  font:13px/1.6 ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;color:var(--fg)}
.md-body{max-width:44rem}
.md-body h1,.md-body h2,.md-body h3,.md-body h4{line-height:1.3;margin:1.3em 0 .5em;font-weight:650}
.md-body h1{font-size:1.7rem;border-bottom:1px solid var(--line);padding-bottom:.2em}
.md-body h2{font-size:1.35rem;border-bottom:1px solid var(--line);padding-bottom:.2em}
.md-body h3{font-size:1.12rem}.md-body h4{font-size:1rem}
.md-body p,.md-body ul,.md-body ol,.md-body blockquote{margin:.6em 0}
.md-body a{color:var(--acc)}
.md-body code{background:var(--code);padding:.12em .35em;border-radius:4px;
  font:.86em ui-monospace,SFMono-Regular,Menlo,Consolas,monospace}
.md-body pre.md-pre{background:var(--code);padding:.8em 1em;border-radius:8px;overflow:auto}
.md-body pre.md-pre code{background:none;padding:0}
.md-body blockquote{border-left:3px solid var(--line);padding-left:1em;color:var(--mut);margin-left:0}
.md-body hr{border:none;border-top:1px solid var(--line);margin:1.4em 0}
.md-body img,.md-img{max-width:100%}
.md-img{display:inline-block;color:var(--mut);font-size:.9em}
.md-body ul,.md-body ol{padding-left:1.4em}
.txt-more{margin-top:1rem;padding-top:.7rem;border-top:1px solid var(--line);
  color:var(--mut);font:13px/1.5 ui-sans-serif,sans-serif}
</style></head><body>`

const textDocTail = `</body></html>`
