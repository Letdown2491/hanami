package dashboard

import (
	"context"
	"testing"
	"time"

	"hanami/internal/session"
)

// invalidateCacheFor must MARK a view stale (keep the entry + drive nodes) so the next
// render serves last-good and refreshes behind it, not blank to empty. invalidateCacheHard
// still drops both, for wholesale changes (migration).
func TestInvalidateCacheForMarksStaleNotDeleted(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk := "aaaa"

	// Seed a warm cache entry + a drive-node cache entry for pk.
	d.mu.Lock()
	d.cache[pk] = hydrateEntry{at: time.Now()}
	d.driveNodes[pk] = driveNodesEntry{}
	d.mu.Unlock()

	d.invalidateCacheFor(pk)

	d.mu.Lock()
	c, ok := d.cache[pk]
	_, hasNodes := d.driveNodes[pk]
	d.mu.Unlock()
	if !ok {
		t.Fatal("invalidateCacheFor should keep the entry (stale), not delete it")
	}
	if !c.at.IsZero() {
		t.Errorf("entry should be marked stale (at zeroed), got at=%v", c.at)
	}
	if !hasNodes {
		t.Error("invalidateCacheFor should keep the cached drive nodes (overlay covers the change)")
	}

	// Hard invalidation drops both.
	d.invalidateCacheHard(pk)
	d.mu.Lock()
	_, ok = d.cache[pk]
	_, hasNodes = d.driveNodes[pk]
	d.mu.Unlock()
	if ok || hasNodes {
		t.Error("invalidateCacheHard should drop both the view and the drive nodes")
	}
}
