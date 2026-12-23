package dashboard

import (
	"mime"
	"net/http"
	"strconv"
	"strings"

	"hanami/internal/blossom"
)

// This is the WIRE upload surface (BUD-02/05/06), driven by BUD-11-signed
// requests from any Blossom client. The dashboard's own cookie-authed multipart
// upload is Dashboard.Upload in actions.go; both funnel into keepLocal.
//
// UploadInbound implements BUD-02 `PUT /upload` and BUD-06 `HEAD /upload`.
// hanami owns the endpoint rather than pre-checking khatru's: khatru buffers and
// hashes the whole blob a SECOND time (doubling peak memory for any upload that
// declared X-SHA-256, which the guard had to buffer to verify), re-parses and
// re-verifies the token, writes a descriptor we cannot add BUD-08's nip94 field
// to, and answers an invalid token with 404. Owning it makes /upload and /media one implementation
// and leaves khatru's RejectUpload hook as a backstop for a bare relay.
func (d *Dashboard) UploadInbound(w http.ResponseWriter, r *http.Request) {
	d.wireUpload(w, r, "upload")
}

// MediaInbound implements BUD-05 `/media` as identity optimization: hanami
// transcodes nothing, so the "optimized" result is the original bytes, stored
// under the member's ownership and returned as a standard blob descriptor
// (BUD-05 permits a no-op when the server has nothing to improve). The
// trade-off accepted here: the dominant real-world use of /media is
// metadata/EXIF stripping before publishing, and hanami stores the original
// bytes verbatim; the unchanged sha in the returned descriptor is the client's
// honest signal that nothing was optimized. hanami must own the route because
// khatru's /media is a 307 to /upload, whose t=upload check rejects every
// valid t=media token.
func (d *Dashboard) MediaInbound(w http.ResponseWriter, r *http.Request) {
	d.wireUpload(w, r, "media")
}

// wireUpload is the one ingest implementation behind both endpoints; they differ
// only in the BUD-11 verb their token must carry (tokenVerb, not to be confused
// with the HTTP method).
func (d *Dashboard) wireUpload(w http.ResponseWriter, r *http.Request, tokenVerb string) {
	switch r.Method {
	case http.MethodHead:
		d.uploadWouldAccept(w, r, tokenVerb)
	case http.MethodPut:
		d.storeUpload(w, r, tokenVerb)
	default:
		wireError(w, tokenVerb+" accepts PUT or HEAD", http.StatusMethodNotAllowed)
	}
}

// uploadWouldAccept answers BUD-06's pre-flight: would an upload with these
// declared headers be accepted, without sending the bytes? Declared-header
// validation first (411/400/413 name the specific problem), then auth, then the
// same quota question the real upload will ask.
func (d *Dashboard) uploadWouldAccept(w http.ResponseWriter, r *http.Request, tokenVerb string) {
	size, msg, code := uploadPrecheckReject(r.Header, d.cfg.MaxBlobSize)
	if code != 0 {
		wireError(w, msg, code)
		return
	}
	ev, msg, code := d.wireAuthMember(r, tokenVerb)
	if ev == nil {
		wireError(w, msg, code)
		return
	}
	// The declared sha is required and validated above, so the pre-flight can ask
	// the real question, dedup credit included: a member at quota re-uploading a
	// blob they ALREADY own is free, and answering 413 there would make hanami's
	// own client abandon an upload the server would have accepted.
	sha := strings.ToLower(strings.TrimSpace(r.Header.Get("X-SHA-256")))
	if !blossom.TokenCoversBlob(ev, sha) {
		wireError(w, errBlobNotCovered, http.StatusForbidden)
		return
	}
	if msg, code := d.quotaReject(ev.PubKey, sha, size); code != 0 {
		wireError(w, msg, code)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (d *Dashboard) storeUpload(w http.ResponseWriter, r *http.Request, tokenVerb string) {
	// Declared oversize is rejected FIRST, before the token is verified: it's a free
	// integer comparison, so a flood of oversize requests never costs a signature
	// verification each. The read is then bounded so a lying Content-Length can't
	// stream past the cap either.
	if d.cfg.MaxBlobSize > 0 {
		if r.ContentLength > d.cfg.MaxBlobSize {
			wireError(w, "blob exceeds the server's max size", http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, d.cfg.MaxBlobSize)
	}
	ev, msg, code := d.wireAuthMember(r, tokenVerb)
	if ev == nil {
		wireError(w, msg, code)
		return
	}
	// BUD-11: the token must commit to this blob. A token naming none, or not the
	// declared one, is refused before any bytes are buffered; the real hash is
	// checked below.
	declared := strings.ToLower(strings.TrimSpace(r.Header.Get("X-SHA-256")))
	if ev.Tags.Find("x") == nil || (isSHA256(declared) && !blossom.TokenCoversBlob(ev, declared)) {
		wireError(w, errBlobNotCovered, http.StatusForbidden)
		return
	}
	// Refuse an upload the quota can't hold BEFORE buffering it, but only for a
	// body big enough to be worth an extra quota question, and only when the client
	// declared a hash. The hash is needed for dedup credit: without it a member at
	// quota re-uploading a blob they already own would be wrongly refused. The size
	// floor matters because a quota check is O(blobs owned) against a single-
	// connection SQLite (see quotaReject), so paying it to avoid buffering a small
	// body is a bad trade, and keepLocal decides authoritatively either way.
	if isSHA256(declared) && r.ContentLength >= quotaPrecheckMinBytes {
		if msg, code := d.quotaReject(ev.PubKey, declared, r.ContentLength); code != 0 {
			wireError(w, msg, code)
			return
		}
	}
	// Bound concurrent ingestions: each holds a whole blob in memory. Acquired
	// after every cheap reject above so none of them holds a slot.
	if !d.ingest.acquire(r.Context()) {
		return
	}
	defer d.ingest.release()
	// One pass: buffer, hash, and verify any declared X-SHA-256 (409 on mismatch,
	// 400 malformed). Unlike the khatru path this is the ONLY copy of the blob.
	body, sha, msg, code := readVerifiedBody(r)
	if code != 0 {
		wireError(w, msg, code)
		return
	}
	if len(body) == 0 {
		wireError(w, "empty request body", http.StatusBadRequest)
		return
	}
	if !blossom.TokenCoversBlob(ev, sha) {
		wireError(w, errBlobNotCovered, http.StatusForbidden)
		return
	}
	ctype, ext := sniffBlobType(body, r.Header.Get("Content-Type"))
	if err := d.keepLocal(r.Context(), ev.PubKey, sha, ext, ctype, body); err != nil {
		wireStoreError(w, err)
		return
	}
	d.writeBlobDescriptor(w, sha, len(body), ctype, ext)
}

// quotaPrecheckMinBytes is the body size above which storeUpload asks the quota
// question before buffering. Below it, the buffer is cheaper than the scan.
const quotaPrecheckMinBytes = 4 << 20

// sniffBlobType decides a stored blob's content type from its BYTES, falling
// back to the client's declared type only when the content is unrecognisable.
// Sniffing first matches what khatru did on this path and keeps a member from
// mislabelling a blob for anyone who later reads it (the raw wire serve
// neutralises scriptable types anyway, see safeBlobWriter, but the stored type
// is what clients and the dashboard show). The extension mirrors khatru's own
// table so descriptor URLs keep their familiar `<sha>.png` shape.
func sniffBlobType(body []byte, declared string) (ctype, ext string) {
	ctype = sniffType(body) // "" when the bytes say nothing
	if i := strings.IndexByte(ctype, ';'); i >= 0 {
		// sniffType keeps DetectContentType's parameters ("; charset=utf-8"); the
		// stored type is a bare media type so it compares cleanly everywhere.
		ctype = strings.TrimSpace(ctype[:i])
	}
	want := ""
	if declared != "" {
		if mt, _, err := mime.ParseMediaType(declared); err == nil {
			want = strings.ToLower(mt)
		}
	}
	switch {
	case ctype == "":
		// Unrecognisable bytes: the client's word is all there is.
		ctype = want
	case ctype == "text/plain" && strings.HasPrefix(want, "text/"),
		ctype == "text/plain" && isTextData(want):
		// DetectContentType answers text/plain for ANY printable bytes, so JSON,
		// CSV, YAML, Markdown and friends would all lose their real type. Take the
		// client's word only when it is itself a text format: that keeps the
		// anti-mislabelling property (binary can never be relabelled text, or text
		// binary) while not flattening every structured text format.
		ctype = want
	case ctype == "application/zip" && want == "application/vnd.android.package-archive":
		// An APK is a zip. khatru made the same exception, and without it Android
		// clients get a .zip they can't install.
		ctype = want
	}
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	return ctype, wireBlobExt(ctype)
}

// isTextData reports whether a media type is a text format that DetectContentType
// would flatten to text/plain (it sniffs bytes, not structure).
func isTextData(mt string) bool {
	switch mt {
	case "application/json", "application/ld+json", "application/xml",
		"application/yaml", "application/x-yaml", "application/toml",
		"application/x-ndjson", "application/csv":
		return true
	}
	return strings.HasSuffix(mt, "+json") || strings.HasSuffix(mt, "+xml")
}

// wireBlobExt is the canonical extension for a content type. The explicit cases
// match khatru's getExtension, so blobs uploaded before and after hanami took
// this endpoint over carry the same extension for the same TYPE; anything else
// falls back to the stdlib's table. A forced fork: khatru's getExtension is
// unexported, so it can't be imported. Note the inputs differ even though the
// tables agree, khatru sniffed to an extension and derived the type from it
// (round-tripping text/plain into .asc), while hanami sniffs the type and
// derives the extension, so identical bytes can land on a different extension
// than khatru chose.
func wireBlobExt(ctype string) string {
	// Callers include /mirror, which passes a source server's raw Content-Type
	// with parameters attached; without stripping them nothing matches below.
	if i := strings.IndexByte(ctype, ';'); i >= 0 {
		ctype = strings.TrimSpace(ctype[:i])
	}
	switch ctype {
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "video/mp4":
		return ".mp4"
	case "application/vnd.android.package-archive":
		return ".apk"
	// Pinned because the stdlib's table is host-dependent (it merges
	// /etc/mime.types when present): text/plain resolves to ".asc" on a Debian
	// desktop and ".text" in a slim container, and text/html to ".ehtml". A blob's
	// URL should not depend on which machine stored it.
	case "text/plain":
		return ".txt"
	case "text/html":
		return ".html"
	case "text/csv":
		return ".csv"
	case "application/json":
		return ".json"
	case "application/pdf":
		return ".pdf"
	case "application/zip":
		return ".zip"
	}
	if exts, _ := mime.ExtensionsByType(ctype); len(exts) > 0 {
		return exts[0]
	}
	return ""
}

// uploadPrecheckReject maps the declared headers of a HEAD /upload (or /media) to
// BUD-06's rejection codes: 411 for a missing X-Content-Length, 400 for a
// malformed length or missing/malformed X-SHA-256, 413 over the size cap. It
// returns the parsed size so the caller doesn't re-parse it. code 0 = the headers
// are fine; auth, membership, and quota are still the caller's to check.
func uploadPrecheckReject(hdr http.Header, maxBlob int64) (size int64, msg string, code int) {
	cl := strings.TrimSpace(hdr.Get("X-Content-Length"))
	if cl == "" {
		return 0, "missing X-Content-Length header", http.StatusLengthRequired
	}
	n, err := strconv.ParseInt(cl, 10, 64)
	if err != nil || n <= 0 {
		return 0, "malformed X-Content-Length header", http.StatusBadRequest
	}
	if maxBlob > 0 && n > maxBlob {
		return n, "blob exceeds the server's max size", http.StatusRequestEntityTooLarge
	}
	sha := strings.ToLower(strings.TrimSpace(hdr.Get("X-SHA-256")))
	if sha == "" {
		return n, "missing X-SHA-256 header", http.StatusBadRequest
	}
	if !isSHA256(sha) {
		return n, "malformed X-SHA-256 header", http.StatusBadRequest
	}
	return n, "", 0
}
