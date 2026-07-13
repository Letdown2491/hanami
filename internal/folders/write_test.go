package folders

import (
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
)

// rawFolder builds a realistic source event: a "folder" path tag and a
// "share-policy" the parser ignores, so we can prove edits preserve them.
func rawFolder() *nostr.Event {
	return &nostr.Event{
		Kind: FolderKind,
		Tags: nostr.Tags{
			{"d", FolderPrefix + "Docs"},
			{"folder", "Docs"},
			{"name", "Docs"},
			{"x", "aa11"},
			{"x", "bb22"},
			{"bloom", "file", "aa11", `{"name":"report.pdf","uploaded":123}`},
			{"bloom", "visibility", "private"},
			{"bloom", "share-policy", "all"},
		},
	}
}

func hasTag(tags nostr.Tags, want ...string) bool {
	for _, t := range tags {
		if len(t) >= len(want) {
			ok := true
			for i := range want {
				if t[i] != want[i] {
					ok = false
					break
				}
			}
			if ok {
				return true
			}
		}
	}
	return false
}

// Editing preserves every tag the parser doesn't model.
func TestEditPreservesUnknownTags(t *testing.T) {
	f := ParseFolder(rawFolder())
	ev, ok := f.EditEvent(func(tags *nostr.Tags) { SetName(tags, "aa11", "final.pdf") })
	if !ok {
		t.Fatal("EditEvent returned ok=false for a folder with a source event")
	}
	if !hasTag(ev.Tags, "folder", "Docs") {
		t.Error("dropped the folder path tag")
	}
	if !hasTag(ev.Tags, "bloom", "share-policy", "all") {
		t.Error("dropped the share-policy tag")
	}
	if !hasTag(ev.Tags, "bloom", "visibility", "private") {
		t.Error("dropped visibility")
	}
	// Re-parse: the rename took, membership intact.
	got := ParseFolder(&ev)
	if BuildNameMap([]Folder{*got})["aa11"] != "final.pdf" {
		t.Error("rename did not apply")
	}
	if !got.HasFile("aa11") || !got.HasFile("bb22") {
		t.Error("membership changed unexpectedly")
	}
}

// The rename keeps other JSON keys in the file hint (e.g. "uploaded").
func TestSetNameKeepsOtherHintKeys(t *testing.T) {
	f := ParseFolder(rawFolder())
	ev, _ := f.EditEvent(func(tags *nostr.Tags) { SetName(tags, "aa11", "renamed.pdf") })
	found := ""
	for _, tg := range ev.Tags {
		if len(tg) >= 4 && tg[0] == "bloom" && tg[1] == "file" && tg[2] == "aa11" {
			found = tg[3]
		}
	}
	if !strings.Contains(found, "uploaded") || !strings.Contains(found, "renamed.pdf") {
		t.Errorf("hint JSON lost data: %q", found)
	}
}

func TestAddAndRemoveMember(t *testing.T) {
	f := ParseFolder(rawFolder())

	ev, _ := f.EditEvent(func(tags *nostr.Tags) { AddMember(tags, "CC33", "new.txt") })
	got := ParseFolder(&ev)
	if !got.HasFile("cc33") || BuildNameMap([]Folder{*got})["cc33"] != "new.txt" {
		t.Error("AddMember did not add membership + name")
	}

	ev2, _ := f.EditEvent(func(tags *nostr.Tags) { RemoveMember(tags, "aa11") })
	got2 := ParseFolder(&ev2)
	if got2.HasFile("aa11") {
		t.Error("RemoveMember left membership")
	}
	if BuildNameMap([]Folder{*got2})["aa11"] != "" {
		t.Error("RemoveMember left a dangling name hint")
	}
	if !got2.HasFile("bb22") {
		t.Error("RemoveMember removed the wrong file")
	}
}

func TestEditWithoutSourceEventFails(t *testing.T) {
	f := Folder{Identifier: FolderPrefix + "X"} // synthesised, no Raw
	if _, ok := f.EditEvent(func(*nostr.Tags) {}); ok {
		t.Error("EditEvent should refuse to rebuild a folder with no source event")
	}
}

// SetName on a member with no prior hint adds one without disturbing others.
func TestSetNameAddsHintForBareMember(t *testing.T) {
	f := ParseFolder(rawFolder())
	ev, _ := f.EditEvent(func(tags *nostr.Tags) { SetName(tags, "bb22", "labelled.bin") })
	got := ParseFolder(&ev)
	if BuildNameMap([]Folder{*got})["bb22"] != "labelled.bin" {
		t.Error("did not add a hint for a bare member")
	}
	if BuildNameMap([]Folder{*got})["aa11"] != "report.pdf" {
		t.Error("disturbed an existing hint")
	}
}

func TestNewFolderEvent(t *testing.T) {
	ev := NewFolderEvent("Images/My Photos")
	got := ParseFolder(&ev)
	if got == nil {
		t.Fatal("new folder event did not parse")
	}
	if got.Path != "Images/My Photos" {
		t.Errorf("path = %q", got.Path)
	}
	if got.Name != "My Photos" {
		t.Errorf("name = %q, want last segment", got.Name)
	}
	if !hasTag(ev.Tags, "d", "bloom-folder:Images%2FMy%20Photos") {
		t.Errorf("d-tag not encoded like Bloom: %v", ev.Tags)
	}
	if !hasTag(ev.Tags, "folder", "Images/My Photos") || !hasTag(ev.Tags, "bloom", "share-policy", "all") {
		t.Error("missing folder/share-policy tags")
	}
	if len(got.SHAs) != 0 {
		t.Error("new folder should have no members")
	}
}

func TestDeleteEventAddress(t *testing.T) {
	ev := DeleteEvent("PUBKEYHEX", FolderPrefix+"Docs")
	if ev.Kind != 5 {
		t.Errorf("kind = %d, want 5", ev.Kind)
	}
	if !hasTag(ev.Tags, "a", "30000:PUBKEYHEX:bloom-folder:Docs") || !hasTag(ev.Tags, "k", "30000") {
		t.Errorf("deletion tags wrong: %v", ev.Tags)
	}
}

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
