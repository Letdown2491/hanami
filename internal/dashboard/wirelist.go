package dashboard

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"

	khatrublossom "github.com/fiatjaf/khatru/blossom"
)

// ListInbound implements BUD-12 `GET /list/<pubkey>`, replacing khatru's
// handler: BUD-12 makes cursor+limit pagination a MUST and khatru ignores every
// query parameter, so a paging client would silently re-fetch the full list on
// each page. Policy matches the RejectList hook: members only, and only your
// own list (which hashes another member owns must not leak).
func (d *Dashboard) ListInbound(w http.ResponseWriter, r *http.Request) {
	ev, msg, code := d.wireAuthMember(r, "list")
	if ev == nil {
		wireError(w, msg, code)
		return
	}
	pubkey := strings.TrimPrefix(r.URL.Path, "/list/")
	if ev.PubKey != pubkey {
		wireError(w, "you can only list your own blobs", http.StatusForbidden)
		return
	}
	q := r.URL.Query()
	num := func(key string) (uint64, bool) {
		v := q.Get(key)
		if v == "" {
			return 0, true
		}
		n, err := strconv.ParseUint(v, 10, 63)
		return n, err == nil
	}
	limit, okL := num("limit")
	offset, okO := num("offset")
	since, okS := num("since")
	until, okU := num("until")
	cursor := strings.ToLower(strings.TrimSpace(q.Get("cursor")))
	if !okL || !okO || !okS || !okU || (cursor != "" && !isSHA256(cursor)) {
		wireError(w, "malformed query parameter", http.StatusBadRequest)
		return
	}
	// A hard page cap keeps one request from serializing an unbounded list;
	// clients continue from the last returned sha via ?cursor, so a capped page
	// is still a complete listing, just paginated.
	const listPageCap = 10000
	if limit == 0 || limit > listPageCap {
		limit = listPageCap
	}
	ch, err := d.store.List(r.Context(), pubkey)
	if err != nil {
		wireError(w, "failed to query: "+err.Error(), http.StatusInternalServerError)
		return
	}
	list := []khatrublossom.BlobDescriptor{}
	for bd := range ch {
		if since != 0 && uint64(bd.Uploaded) < since {
			continue
		}
		if until != 0 && uint64(bd.Uploaded) > until {
			continue
		}
		list = append(list, bd)
	}
	// BUD-12: descending by upload time; sha breaks ties so cursor pages are
	// stable across requests.
	sort.Slice(list, func(i, j int) bool {
		if list[i].Uploaded != list[j].Uploaded {
			return list[i].Uploaded > list[j].Uploaded
		}
		return list[i].SHA256 > list[j].SHA256
	})
	if cursor != "" {
		// The cursor names the last blob of the previous page, excluded from the
		// results. A cursor that no longer exists (deleted between pages) ends the
		// listing rather than restarting it and re-sending duplicates.
		rest := []khatrublossom.BlobDescriptor{}
		for i := range list {
			if list[i].SHA256 == cursor {
				rest = append(rest, list[i+1:]...)
				break
			}
		}
		list = rest
	}
	if offset > 0 {
		if offset >= uint64(len(list)) {
			list = list[:0]
		} else {
			list = list[offset:]
		}
	}
	if uint64(len(list)) > limit {
		list = list[:limit]
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(list)
}
