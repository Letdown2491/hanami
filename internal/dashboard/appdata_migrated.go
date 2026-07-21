package dashboard

import "net/http"

// migratedDoc is the Bloom->drive migration-complete marker: a durable fact that
// follows the npub, so any instance knows the migration is done without re-inferring
// it from a (flaky) drive-vs-legacy diff every render. See docs/plan-0.8.0.md.
type migratedDoc struct {
	CompletedAt int64 `json:"completedAt"` // unix seconds
	ItemCount   int   `json:"itemCount"`
}

// migratedMarker returns the migration-complete marker and whether it's set. It's
// app-data (no local cookie), so it reads as unset when sync is off or the session
// can't decrypt. Delegates to the shared appdata cache.
func (d *Dashboard) migratedMarker(r *http.Request) (migratedDoc, bool) {
	doc := d.migratedCache.effective(r)
	return doc, doc.CompletedAt > 0
}
