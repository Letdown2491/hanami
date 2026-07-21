package dashboard

import (
	"testing"

	"hanami/internal/folders"
)

// A folder's displayed count is its whole subtree's files, so a container folder
// (files only in subfolders) doesn't read "0 items".
func TestSubtreeFileCounts(t *testing.T) {
	shas := func(n int) []string {
		s := make([]string, n)
		return s
	}
	fs := []folders.Folder{
		{Path: "Screenshots", SHAs: nil}, // container: no direct files
		{Path: "Screenshots/Bloom", SHAs: shas(31)},
		{Path: "Screenshots/Hanami", SHAs: shas(7)},
		{Path: "Images", SHAs: shas(16)}, // has both direct files and a subfolder
		{Path: "Images/Memes", SHAs: shas(40)},
		{Path: "Logos", SHAs: shas(12)}, // leaf, no subfolders
	}
	c := subtreeFileCounts(fs)

	if got := c["Screenshots"]; got != 38 { // 31 + 7, no direct files of its own
		t.Errorf("Screenshots = %d, want 38", got)
	}
	if got := c["Screenshots/Bloom"]; got != 31 {
		t.Errorf("Screenshots/Bloom = %d, want 31", got)
	}
	if got := c["Images"]; got != 56 { // 16 direct + 40 nested
		t.Errorf("Images = %d, want 56", got)
	}
	if got := c["Images/Memes"]; got != 40 {
		t.Errorf("Images/Memes = %d, want 40", got)
	}
	if got := c["Logos"]; got != 12 {
		t.Errorf("Logos = %d, want 12", got)
	}
}
