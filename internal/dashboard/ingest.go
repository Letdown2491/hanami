package dashboard

import "context"

// ingestLimiter bounds how many blob ingestions run at once. Every ingest buffers
// a whole blob in memory to content-address it, so without a cap N concurrent
// uploads hold N blobs at once; peak memory is roughly cap * max_blob_size. A
// saturated caller blocks until a slot frees or its request context is canceled
// (queued callers have not read their bodies yet, so memory stays bounded at cap).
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
