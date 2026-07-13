package dashboard

import (
	"bufio"
	"compress/gzip"
	"errors"
	"net"
	"net/http"
	"strings"
)

// gzipMiddleware compresses text responses (HTML, CSS, JS, SVG, JSON) when the
// client accepts gzip. It is deliberately content-type aware and Range-safe: it
// never touches blob/thumbnail/avatar bytes (already-compressed binaries) or
// partial (206) responses, where gzip would corrupt media seeking. WebSocket
// upgrades are skipped entirely, and Hijack/Flush pass through so the relay's
// live connections keep working.
//
// This matters most for the proxy-less deployments the README targets (loopback
// + Tailscale): the library page is ~289 KB uncompressed → ~21 KB gzipped.
func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "" || !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w}
		defer gw.Close()
		next.ServeHTTP(gw, r)
	})
}

type gzipResponseWriter struct {
	http.ResponseWriter
	gz       *gzip.Writer
	wroteHdr bool
	passthru bool // response isn't compressible (binary / Range / pre-encoded)
}

func (g *gzipResponseWriter) WriteHeader(status int) {
	if g.wroteHdr {
		return
	}
	g.wroteHdr = true
	h := g.Header()
	// Skip: partial content (Range), an already-encoded body, or a non-text type.
	if status == http.StatusPartialContent || h.Get("Content-Range") != "" ||
		h.Get("Content-Encoding") != "" || !compressibleType(h.Get("Content-Type")) {
		g.passthru = true
		g.ResponseWriter.WriteHeader(status)
		return
	}
	h.Del("Content-Length") // the compressed length differs; force chunked
	h.Set("Content-Encoding", "gzip")
	h.Add("Vary", "Accept-Encoding")
	g.gz = gzip.NewWriter(g.ResponseWriter)
	g.ResponseWriter.WriteHeader(status)
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) {
	if !g.wroteHdr {
		// A handler that writes without WriteHeader implies 200; make sure a
		// Content-Type exists so the compressibility decision is correct.
		if g.Header().Get("Content-Type") == "" {
			g.Header().Set("Content-Type", http.DetectContentType(b))
		}
		g.WriteHeader(http.StatusOK)
	}
	if g.passthru {
		return g.ResponseWriter.Write(b)
	}
	return g.gz.Write(b)
}

func (g *gzipResponseWriter) Close() {
	if g.gz != nil {
		_ = g.gz.Close()
	}
}

// Flush lets streaming handlers push bytes through the gzip writer.
func (g *gzipResponseWriter) Flush() {
	if g.gz != nil {
		_ = g.gz.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack passes through for WebSocket upgrades (the relay's live connections).
func (g *gzipResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hj, ok := g.ResponseWriter.(http.Hijacker); ok {
		return hj.Hijack()
	}
	return nil, nil, errors.New("gzip: underlying ResponseWriter is not a Hijacker")
}

// compressibleType reports whether a Content-Type is worth gzipping — text-ish
// formats only. Binary types (images, video, fonts, octet-stream) are already
// compressed, so gzip would burn CPU for nothing.
func compressibleType(ct string) bool {
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	switch strings.TrimSpace(ct) {
	case "text/html", "text/css", "text/plain", "text/xml",
		"application/javascript", "text/javascript",
		"application/json", "application/xml", "image/svg+xml":
		return true
	}
	return false
}
