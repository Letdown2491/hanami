package dashboard

import "context"

// ingestLimiter bounds how many blob ingestions run at once. Every ingest buffers
// a whole blob in memory to content-address it, so without a cap N concurrent
// uploads hold N blobs at once; peak memory is roughly cap * max_blob_size. A
// saturated caller blocks until a slot frees or its request context is canceled
// (queued callers have not read their bodies yet, so memory stays bounded at cap).
//
// The Dashboard keeps TWO of these: `ingest` for local blob uploads (the client streams
// the bytes to us) and `readFetch` for operations that fetch a blob from a REMOTE (a
// member's servers or a URL: thumbnails, views, private reads, copy/mirror, share serve).
// They are separate so a slow or black-hole remote fetch, which can hold a slot for up to
// fetchTimeout * servers, can never starve local uploads (and vice versa). The tradeoff is
// a peak-memory ceiling of roughly 2 * cap * max_blob_size instead of cap * max_blob_size.
type ingestLimiter struct{ slots chan struct{} }

func newIngestLimiter(n int) *ingestLimiter {
	if n <= 0 {
		n = 8
	}
	return &ingestLimiter{slots: make(chan struct{}, n)}
}

// acquire takes a slot, blocking until one is free or ctx is done. It reports
// whether a slot was taken; a false return (client gone) means the caller must
// NOT release.
func (l *ingestLimiter) acquire(ctx context.Context) bool {
	select {
	case l.slots <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (l *ingestLimiter) release() { <-l.slots }
