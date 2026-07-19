package dashboard

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"hanami/internal/session"
)

// The sidebar renders four labeled zones: Library, Folders, Browse, Peers. Shared
// sits in Library, Folders is a collapsible zone header (its header is the fold
// toggle), and Peers is its own zone header rather than a nested parent row.
func TestSidebarZones(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)

	data := libraryData{
		AtRoot:        true,
		PrivateCount:  1,
		Folders:       []navFolder{{Name: "Docs", Href: "/f"}},
		Servers:       []navServer{{Label: "This server", Local: true, OK: true, Count: 5}},
		Peers:         []navPeer{{Label: "backup", OK: true, Synced: true}},
		PeersPollHref: "/peers-poll?v=1",
		Collapsed:     map[string]bool{},
	}
	var buf bytes.Buffer
	if err := d.library.ExecuteTemplate(&buf, "sidebar-inner", data); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	for _, want := range []string{
		`class="sb-sec">Library`,      // Library zone header
		`class="sb-toggle sb-zhead">`, // Folders/Peers zone headers double as collapse toggles
		"Folders",                     // the Folders label
		`href="/shares"`,              // Shared row lives in the Library zone
		`class="sb-sec">Browse`,       // Browse zone header (Kinds / Servers)
		`data-sec="peers"`,            // Peers is its own collapsible zone, not a nested parent row
		"sb-grp-items",                // folder items indented under their header
		">Docs<",                      // the folder itself, indented
	} {
		if !strings.Contains(html, want) {
			t.Errorf("sidebar missing %q", want)
		}
	}
	// Only one "Peers" (the zone header), never a second redundant parent row.
	if n := strings.Count(html, ">Peers"); n != 1 {
		t.Errorf("expected exactly one Peers zone header, got %d", n)
	}
}

// The Shared view renders inside the library shell: sidebar present, Shared row
// active, the share list in the main pane, and the file-browsing toolbar + upload
// FAB hidden (nothing to search or upload into on this view).
func TestSharedViewInShell(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)

	var buf bytes.Buffer
	data := libraryData{SharedActive: true, CanWrite: true, Collapsed: map[string]bool{}}
	if err := d.library.Execute(&buf, data); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	for _, want := range []string{
		`class="sidebar"`,                   // the full shell, not a bare standalone page
		`class="sb-item on" href="/shares"`, // Shared is the active sidebar item
		"No shared links yet",               // the shares pane (empty state, no shares seeded)
	} {
		if !strings.Contains(html, want) {
			t.Errorf("shared view missing %q", want)
		}
	}
	for _, unwant := range []string{
		`class="tb-search`, // file search is hidden on the Shared view
		`class="fab"`,      // upload FAB is hidden on the Shared view
	} {
		if strings.Contains(html, unwant) {
			t.Errorf("shared view should not contain %q", unwant)
		}
	}
}

// Shared links is a sidebar view now, so the account (avatar) menu no longer links
// to it; Help / Settings / Sign out remain.
func TestAccountMenuHasNoSharedLinks(t *testing.T) {
	if strings.Contains(acctMenuHTML, "Shared links") {
		t.Error("account menu should no longer contain a Shared links entry")
	}
	for _, want := range []string{">Help<", ">Settings<", "Sign out"} {
		if !strings.Contains(acctMenuHTML, want) {
			t.Errorf("account menu missing %q", want)
		}
	}
}
