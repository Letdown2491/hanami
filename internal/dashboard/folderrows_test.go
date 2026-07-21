package dashboard

import (
	"testing"

	"hanami/internal/folders"
)

// folderTreeRows derives nesting from the parent-child structure, not the input order,
// so a scrambled folder list (as the drive's node-id order produces) still comes out in
// correct depth-first tree order with correct depths.
func TestFolderTreeRows(t *testing.T) {
	// Structure: Documents (no children); Images > {Screenshots > {signet, torii},
	// Wallpapers}. Fed in a deliberately scrambled order.
	fs := []folders.Folder{
		{Path: "Images/Screenshots/torii", Name: "torii"},
		{Path: "Documents", Name: "Documents"},
		{Path: "Images/Wallpapers", Name: "Wallpapers"},
		{Path: "Images", Name: "Images"},
		{Path: "Images/Screenshots", Name: "Screenshots"},
		{Path: "Images/Screenshots/signet", Name: "signet"},
	}
	want := []struct {
		name  string
		depth int
	}{
		{"Documents", 0},
		{"Images", 0},
		{"Screenshots", 1},
		{"signet", 2}, // siblings sorted by name: signet before torii
		{"torii", 2},
		{"Wallpapers", 1},
	}
	rows := folderTreeRows(fs)
	if len(rows) != len(want) {
		t.Fatalf("got %d rows, want %d: %+v", len(rows), len(want), rows)
	}
	for i, w := range want {
		if rows[i].Folder.Name != w.name || rows[i].Depth != w.depth {
			t.Errorf("row %d = (%q, depth %d), want (%q, %d)", i, rows[i].Folder.Name, rows[i].Depth, w.name, w.depth)
		}
	}
}
