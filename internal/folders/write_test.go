package folders

import (
	"strings"
	"testing"
)

func TestSubtree(t *testing.T) {
	fs := []Folder{
		{Path: "Images"}, {Path: "Images/Screenshots"}, {Path: "Images/Screenshots/Signet"},
		{Path: "Images2"}, {Path: "Docs"},
	}
	got := Subtree(fs, "Images")
	if len(got) != 3 {
		t.Fatalf("subtree size = %d, want 3 (Images + 2 descendants); got %v", len(got), got)
	}
	for _, f := range got {
		if f.Path != "Images" && !strings.HasPrefix(f.Path, "Images/") {
			t.Errorf("subtree leaked unrelated folder %q", f.Path)
		}
	}
	if Subtree(fs, "") != nil {
		t.Error("root subtree should be nil (root delete not supported)")
	}
}
