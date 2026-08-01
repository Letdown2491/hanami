package dashboard

import (
	"encoding/json"
	"html/template"
)

// queueTrack is one entry in the player's queue. URL is the same session-gated
// serve path the rest of the UI uses (/blob for public, /app/private-blob for
// private), so an encrypted track needs no special case: both stream with Range
// support, which is what lets the player scrub.
// URL doubles as the identity: it already embeds the sha, so carrying a separate
// sha field would put a 64-char hex string in the payload twice. The player matches
// the clicked track by URL.
type queueTrack struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// audioQueueJSON builds the player's queue for a view: every audio file in it, in
// the order it is displayed.
//
// It is handed the FULL item list, before the page window is applied, which is the
// whole point. The obvious alternative, having player.js collect the rendered grid,
// would silently stop at whatever has lazy-loaded, so a folder with more than
// pageSize tracks would queue only the first screenful and appear to end early.
// Building it server-side costs nothing extra: the complete sorted list already
// exists here, and views with no audio emit nothing at all.
//
// The result is embedded as inert application/json rather than executable script.
// encoding/json escapes <, > and & by default, so a filename containing a closing
// script tag cannot break out of the element.
func audioQueueJSON(items []fileItem) template.JS {
	q := make([]queueTrack, 0, 8)
	for _, it := range items {
		if it.IsFolder || it.Kind != "audio" {
			continue
		}
		q = append(q, queueTrack{Name: it.Name, URL: it.Open})
	}
	if len(q) == 0 {
		return ""
	}
	b, err := json.Marshal(q)
	if err != nil {
		return "" // a view with no queue simply plays single tracks
	}
	return template.JS(b)
}
