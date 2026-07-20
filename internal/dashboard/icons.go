package dashboard

import "html/template"

// iconFuncs exposes a few inline SVG glyphs to the library template so the
// action bar reads as line-art (currentColor, 1.4px strokes) rather than emoji:
// quieter, and consistent across platforms. Pure markup, no client JS.
var iconFuncs = template.FuncMap{
	// abbrev compacts a count for the fixed-width sidebar (1234567 -> "1.2M").
	"abbrev": abbrevCount,
	"icoEye": func() template.HTML {
		return svg(`<path d="M1 8s2.6-4.5 7-4.5S15 8 15 8s-2.6 4.5-7 4.5S1 8 1 8Z"/><circle cx="8" cy="8" r="1.9"/>`)
	},
	"icoLink": func() template.HTML {
		return svg(`<path d="M6.5 9.5 9.5 6.5"/><path d="M7 4.5 8.2 3.3a2.6 2.6 0 0 1 3.7 3.7L10.7 8.2"/><path d="M9 11.5 7.8 12.7a2.6 2.6 0 0 1-3.7-3.7L5.3 7.8"/>`)
	},
	"icoDots": func() template.HTML {
		return svg(`<circle cx="3.5" cy="8" r="1.1"/><circle cx="8" cy="8" r="1.1"/><circle cx="12.5" cy="8" r="1.1"/>`)
	},
	"icoMenu": func() template.HTML {
		return svg(`<path d="M2.5 4.5h11M2.5 8h11M2.5 11.5h11"/>`)
	},
	// Toolbar glyphs, same 16px line-art frame as the action bar, replacing the
	// old unicode symbols (▦ ☰ ⇅ ＋ ↑) so the header matches the rest of the app.
	"icoGrid": func() template.HTML {
		return svg(`<rect x="2.3" y="2.3" width="4.5" height="4.5" rx="1"/><rect x="9.2" y="2.3" width="4.5" height="4.5" rx="1"/><rect x="2.3" y="9.2" width="4.5" height="4.5" rx="1"/><rect x="9.2" y="9.2" width="4.5" height="4.5" rx="1"/>`)
	},
	"icoList": func() template.HTML {
		return svg(`<path d="M5.5 4h8.4M5.5 8h8.4M5.5 12h8.4"/><circle cx="2.7" cy="4" r=".55" fill="currentColor" stroke="none"/><circle cx="2.7" cy="8" r=".55" fill="currentColor" stroke="none"/><circle cx="2.7" cy="12" r=".55" fill="currentColor" stroke="none"/>`)
	},
	// Directional sort glyphs, an arrow plus size-graded bars, so the button
	// itself shows which way the list is ordered (ascending / descending).
	"icoSortAsc": func() template.HTML {
		return svg(`<path d="M4.3 12.8V3.6M4.3 3.6 2.2 5.7M4.3 3.6l2.1 2.1"/><path d="M9 5h2M9 8h3.2M9 11h4.6"/>`)
	},
	"icoSortDesc": func() template.HTML {
		return svg(`<path d="M4.3 3.2v9.2M4.3 12.4l-2.1-2.1M4.3 12.4l2.1-2.1"/><path d="M9 5h4.6M9 8h3.2M9 11h2"/>`)
	},
	"icoSearch": func() template.HTML {
		return svg(`<circle cx="7" cy="7" r="4.3"/><path d="m10.5 10.5 3 3"/>`)
	},
	"icoFolder": func() template.HTML {
		return svg(`<path d="M1.9 4.4a1 1 0 0 1 1-1h3l1.4 1.6h4.8a1 1 0 0 1 1 1v5.6a1 1 0 0 1-1 1H2.9a1 1 0 0 1-1-1Z"/>`)
	},
	// icoPin: a pushpin, for pinned files in the sidebar.
	"icoPin": func() template.HTML {
		return svg(`<path d="M9.5 2.3 13.7 6.5l-1.9.5-2.3 2.3.4 2.4-1 1-2.6-2.6-2.8 2.8-.7-.7 2.8-2.8L3 6.6l1-1 2.4.4L8.7 3.7Z"/>`)
	},
	// icoFolderCard is the large grid-tile folder, macOS-style: a back panel with
	// the tab peeking up behind a rounded front pocket. The two shades give a hint
	// of depth; fill/stroke come from CSS (.folder-svg) so it tints per theme.
	"icoFolderCard": func() template.HTML {
		return template.HTML(`<svg class="folder-svg" viewBox="0 0 92 92" aria-hidden="true">` +
			`<path class="fld-back" d="M10 18 Q10 10 18 10 L36 10 Q42 10 46.46 14.01 L48.28 15.65 Q52 19 57 19 L75 19 Q84 19 84 28 L84 67 Q84 76 75 76 L19 76 Q10 76 10 67 Z"/>` +
			`<path class="fld-front" d="M14 26 L78 26 Q87 26 87 35 L87 75 Q87 84 78 84 L14 84 Q5 84 5 75 L5 35 Q5 26 14 26 Z"/>` +
			`</svg>`)
	},
	"icoFolderPlus": func() template.HTML {
		return svg(`<path d="M1.9 4.4a1 1 0 0 1 1-1h3l1.4 1.6h4.8a1 1 0 0 1 1 1v5.6a1 1 0 0 1-1 1H2.9a1 1 0 0 1-1-1Z"/><path d="M8 7.6v3.2M6.4 9.2h3.2"/>`)
	},
	"icoUpload": func() template.HTML {
		return svg(`<path d="M8 10.6V3.5M5.2 6.3 8 3.5l2.8 2.8"/><path d="M3 11v1.2a1 1 0 0 0 1 1h8a1 1 0 0 0 1-1V11"/>`)
	},
	"icoLock": func() template.HTML {
		return svg(`<rect x="3.2" y="7.1" width="9.6" height="6.4" rx="1.4"/><path d="M5.3 7.1V5.3a2.7 2.7 0 0 1 5.4 0v1.8"/>`)
	},
	"icoGear": func() template.HTML {
		return svg(`<circle cx="8" cy="8" r="2"/><path d="M8 1.9v1.5M8 12.6v1.5M14.1 8h-1.5M3.4 8H1.9M12.3 3.7l-1.1 1.1M4.8 11.2l-1.1 1.1M12.3 12.3l-1.1-1.1M4.8 4.8 3.7 3.7"/>`)
	},
	// The empty-state mark: an ensō (円相), the single open brush circle of zen
	// sumi-e, the app's own visual world, standing in for "nothing here yet."
	// Its own viewBox/scale (CSS sizes it); the gap sits at the top.
	// icoBloom is the hanami blossom (the same five-petal mark as the brand logo),
	// used as the empty-state focal point. Petals sit in a .bloom group so the CSS
	// can animate the whole flower opening.
	"icoBloom": func() template.HTML {
		return template.HTML(`<svg viewBox="0 0 32 32" width="78" height="78" fill="currentColor" aria-hidden="true"><g class="bloom"><ellipse cx="16" cy="8.4" rx="4" ry="6.3"/><ellipse cx="16" cy="8.4" rx="4" ry="6.3" transform="rotate(72 16 16)"/><ellipse cx="16" cy="8.4" rx="4" ry="6.3" transform="rotate(144 16 16)"/><ellipse cx="16" cy="8.4" rx="4" ry="6.3" transform="rotate(216 16 16)"/><ellipse cx="16" cy="8.4" rx="4" ry="6.3" transform="rotate(288 16 16)"/></g></svg>`)
	},
}

// svg wraps path/shape markup in a consistent 16×16 line-art frame.
func svg(inner string) template.HTML {
	return template.HTML(`<svg viewBox="0 0 16 16" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">` + inner + `</svg>`)
}
