package dashboard

import "net/http"

// hanami = 花見, "blossom viewing". The mark is a five-petal sakura. The header
// form uses currentColor (themed via .brand's accent) with a panel-coloured
// centre; the favicon bakes fixed cinnabar + parchment so it reads standalone.

func blossomSVG(petal, center string) string {
	return `<svg class="mark" viewBox="0 0 32 32" aria-hidden="true" xmlns="http://www.w3.org/2000/svg">` +
		`<g fill="` + petal + `">` +
		`<ellipse cx="16" cy="8.4" rx="4" ry="6.3"/>` +
		`<ellipse cx="16" cy="8.4" rx="4" ry="6.3" transform="rotate(72 16 16)"/>` +
		`<ellipse cx="16" cy="8.4" rx="4" ry="6.3" transform="rotate(144 16 16)"/>` +
		`<ellipse cx="16" cy="8.4" rx="4" ry="6.3" transform="rotate(216 16 16)"/>` +
		`<ellipse cx="16" cy="8.4" rx="4" ry="6.3" transform="rotate(288 16 16)"/>` +
		`</g><circle cx="16" cy="16" r="2.6" fill="` + center + `"/></svg>`
}

// brandSVG is the inline header mark (themeable).
const brandSVG = `<svg class="mark" viewBox="0 0 32 32" aria-hidden="true"><g fill="currentColor"><ellipse cx="16" cy="8.4" rx="4" ry="6.3"/><ellipse cx="16" cy="8.4" rx="4" ry="6.3" transform="rotate(72 16 16)"/><ellipse cx="16" cy="8.4" rx="4" ry="6.3" transform="rotate(144 16 16)"/><ellipse cx="16" cy="8.4" rx="4" ry="6.3" transform="rotate(216 16 16)"/><ellipse cx="16" cy="8.4" rx="4" ry="6.3" transform="rotate(288 16 16)"/></g><circle cx="16" cy="16" r="2.6" fill="var(--panel)"/></svg>`

// faviconBytes is the standalone favicon (fixed colours).
var faviconBytes = []byte(blossomSVG("#cf5638", "#efe6d3"))

// Favicon serves the sakura mark as an SVG favicon.
func (d *Dashboard) Favicon(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("content-type", "image/svg+xml")
	w.Header().Set("cache-control", "public, max-age=604800")
	_, _ = w.Write(faviconBytes)
}
