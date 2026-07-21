package dashboard

import (
	"context"
	"testing"
	"time"

	"hanami/internal/library"
	"hanami/internal/session"
)

// Durability and placement must cover loose (unindexed) blobs, not just drive-filed
// ones: withUnindexed unions the cached unindexed set onto the drive-filtered library so
// health/scrub/repair/mirror see every blob on the operator's servers.
func TestWithUnindexedCoversLooseBlobs(t *testing.T) {
	d, _ := testDash(t, session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }))
	sess := &session.Session{Pubkey: "pk1"}
	d.mu.Lock()
	d.cache["pk1"] = hydrateEntry{
		lib:       library.Library{Items: []library.Item{{SHA256: "drivefile"}}},
		unindexed: []library.Item{{SHA256: "looseblob"}},
		at:        time.Now(),
	}
	d.mu.Unlock()

	_, _, lib := d.cachedView(context.Background(), sess)
	full := d.withUnindexed(context.Background(), sess, lib)

	got := map[string]bool{}
	for _, it := range full.Items {
		got[it.SHA256] = true
	}
	if !got["drivefile"] || !got["looseblob"] {
		t.Errorf("full library must include both the drive file and the loose blob; got %v", got)
	}
}
