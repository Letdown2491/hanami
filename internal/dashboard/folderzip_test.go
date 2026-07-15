package dashboard

import (
	"strings"
	"testing"

	"hanami/internal/folders"
)

func TestZipFilename(t *testing.T) {
	cases := map[string]string{
		"Photos":        "Photos",
		"  Trip 2024  ": "Trip 2024",
		"a/b\\c":        "a_b_c",
		`quote"name`:    "quote_name",
		"":              "folder",
		"   ":           "folder",
		"line\nbreak":   "line_break",
	}
	for in, want := range cases {
		if got := zipFilename(in); got != want {
			t.Errorf("zipFilename(%q) = %q, want %q", in, got, want)
		}
	}
	// Over-long names are clamped.
	if got := zipFilename(strings.Repeat("x", 200)); len([]rune(got)) != 80 {
		t.Errorf("long name not clamped to 80 runes, got %d", len([]rune(got)))
	}
}

func TestFolderZipHref(t *testing.T) {
	// A folder with public members gets a link carrying its path.
	withFiles := folders.Folder{Path: "My Docs", SHAs: []string{"aa11"}}
	if got := folderZipHref(withFiles); !strings.Contains(got, "path=My+Docs") {
		t.Errorf("folderZipHref should encode the path, got %q", got)
	}
	// An empty folder yields no link (the menu item is hidden).
	if got := folderZipHref(folders.Folder{Path: "Empty"}); got != "" {
		t.Errorf("empty folder should have no zip href, got %q", got)
	}
}

func TestScrubLabel(t *testing.T) {
	cases := map[int]string{0: "Off", 60: "Every hour", 1440: "Every day", -5: "Off", 90: "Every 90 min"}
	for min, want := range cases {
		if got := scrubLabel(min); got != want {
			t.Errorf("scrubLabel(%d) = %q, want %q", min, got, want)
		}
	}
}
