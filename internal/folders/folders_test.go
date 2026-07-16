package folders

import (
	"reflect"
	"testing"

	"github.com/nbd-wtf/go-nostr"
)

// ev builds a minimal kind-30000 event with the given tags. Mirrors the helper
// in test/folders.test.ts.
func ev(tags nostr.Tags, content string) *nostr.Event {
	return &nostr.Event{Kind: 30000, Tags: tags, Content: content}
}

func TestParsePathNameShasVisibility(t *testing.T) {
	f := ParseFolder(ev(nostr.Tags{
		{"d", "bloom-folder:photos%2Fvacation"},
		{"name", "Vacation"},
		{"x", "AABB"},
		{"x", "ccdd"},
		{"bloom", "visibility", "public"},
	}, ""))
	if f == nil {
		t.Fatal("expected a folder, got nil")
	}
	if f.Path != "photos/vacation" {
		t.Errorf("path = %q, want photos/vacation", f.Path)
	}
	if f.Name != "Vacation" {
		t.Errorf("name = %q, want Vacation", f.Name)
	}
	if !reflect.DeepEqual(f.SHAs, []string{"aabb", "ccdd"}) {
		t.Errorf("shas = %v, want [aabb ccdd]", f.SHAs)
	}
	if f.Visibility != "public" {
		t.Errorf("visibility = %q, want public", f.Visibility)
	}
}

func TestRootFolderDefaults(t *testing.T) {
	f := ParseFolder(ev(nostr.Tags{{"d", "bloom-folder:__root__"}}, ""))
	if f == nil {
		t.Fatal("expected a folder, got nil")
	}
	if f.Path != "" {
		t.Errorf("path = %q, want empty", f.Path)
	}
	if f.Name != "Home" {
		t.Errorf("name = %q, want Home", f.Name)
	}
	if f.Visibility != "private" {
		t.Errorf("visibility = %q, want private (default)", f.Visibility)
	}
}

func TestNameFallsBackToLastSegment(t *testing.T) {
	f := ParseFolder(ev(nostr.Tags{{"d", "bloom-folder:a%2Fb%2Fdocs"}}, ""))
	if f == nil || f.Name != "docs" {
		t.Fatalf("name = %v, want docs", f)
	}
}

func TestIgnoresNonFolderLists(t *testing.T) {
	if ParseFolder(ev(nostr.Tags{{"d", "private"}}, "")) != nil {
		t.Error("d=private should not parse as a folder")
	}
	if ParseFolder(ev(nostr.Tags{{"d", "mute"}}, "")) != nil {
		t.Error("d=mute should not parse as a folder")
	}
}

func TestFileHintNameParsed(t *testing.T) {
	f := ParseFolder(ev(nostr.Tags{
		{"d", "bloom-folder:docs"},
		{"bloom", "file", "DEAD", `{"name":"report.pdf"}`},
	}, ""))
	if f == nil || len(f.Files) != 1 {
		t.Fatalf("expected 1 file, got %v", f)
	}
	if f.Files[0].SHA != "dead" || f.Files[0].Name != "report.pdf" {
		t.Errorf("file = %+v, want {dead report.pdf}", f.Files[0])
	}
}

// The per-folder share policy parses from the event, round-trips through
// SetSharePolicy, and survives a rename (the tag is cloned by EditEvent).
func TestSharePolicyRoundTrip(t *testing.T) {
	ev := NewFolderEvent("Secret")
	f := ParseFolder(&ev)
	if f == nil || !f.Shareable() || f.SharePolicy != "all" {
		t.Fatalf("default policy: %+v", f)
	}
	ev2, ok := f.EditEvent(func(tags *nostr.Tags) { SetSharePolicy(tags, "none") })
	if !ok {
		t.Fatal("EditEvent failed")
	}
	f2 := ParseFolder(&ev2)
	if f2.Shareable() || f2.SharePolicy != "none" {
		t.Fatalf("after set none: policy=%q shareable=%v", f2.SharePolicy, f2.Shareable())
	}
	// Renaming a non-shareable folder must preserve the block.
	ev3, ok := RenameEvent(*f2, "Renamed", "Renamed")
	if !ok {
		t.Fatal("RenameEvent failed")
	}
	if f3 := ParseFolder(&ev3); f3.Shareable() {
		t.Error("policy=none should survive a rename")
	}
	// Re-enabling works.
	ev4, _ := f2.EditEvent(func(tags *nostr.Tags) { SetSharePolicy(tags, "all") })
	if f4 := ParseFolder(&ev4); !f4.Shareable() {
		t.Error("re-enabled folder should be shareable")
	}
}
