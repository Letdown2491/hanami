package dashboard

import (
	"net/http"
)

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
	switch r.Method {
	case http.MethodHead:
		// BUD-05 HEAD /media mirrors BUD-06 HEAD /upload: would the upload be
		// accepted? Declared-header validation first (411/400/413), then auth.
		if msg, code := uploadPrecheckReject(r.Header, d.cfg.MaxBlobSize); code != 0 {
			wireError(w, msg, code)
			return
		}
		if ev, msg, code := d.wireAuthMember(r, "media"); ev == nil {
			wireError(w, msg, code)
			return
		}
		w.WriteHeader(http.StatusOK)
	case http.MethodPut:
		d.mediaUpload(w, r)
	default:
		wireError(w, "media accepts PUT or HEAD", http.StatusMethodNotAllowed)
	}
}

func (d *Dashboard) mediaUpload(w http.ResponseWriter, r *http.Request) {
	ev, msg, code := d.wireAuthMember(r, "media")
	if ev == nil {
		wireError(w, msg, code)
		return
	}
	// Same pre-store protections the guard gives PUT /upload: reject a declared
	// oversize before buffering, bound the read, and hold an ingest slot while a
	// whole blob sits in memory.
	if d.cfg.MaxBlobSize > 0 {
		if r.ContentLength > d.cfg.MaxBlobSize {
			wireError(w, "blob exceeds the server's max size", http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, d.cfg.MaxBlobSize)
	}
	if !d.ingest.acquire(r.Context()) {
		return
	}
	defer d.ingest.release()
	// One pass: buffer, hash, and verify any declared X-SHA-256 (BUD-05: 409 on
	// mismatch, 400 malformed) via the same helper the /upload guard uses.
	body, sha, msg, code := readVerifiedBody(r)
	if code != 0 {
		wireError(w, msg, code)
		return
	}
	if len(body) == 0 {
		wireError(w, "empty request body", http.StatusBadRequest)
		return
	}
	ctype := r.Header.Get("Content-Type")
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	if err := d.keepLocal(r.Context(), ev.PubKey, sha, "", ctype, body); err != nil {
		if err == errQuotaExceeded {
			wireError(w, "storage quota exceeded", http.StatusRequestEntityTooLarge)
			return
		}
		wireError(w, "couldn't store the blob: "+err.Error(), http.StatusInternalServerError)
		return
	}
	d.writeBlobDescriptor(w, sha, len(body), ctype)
}
