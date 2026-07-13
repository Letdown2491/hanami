package folders

import (
	"testing"

	"github.com/nbd-wtf/go-nostr"
)

func folderEvent(d string, created nostr.Timestamp, tags ...nostr.Tag) *nostr.Event {
	base := nostr.Tags{{"d", d}}
	base = append(base, tags...)
	return &nostr.Event{Kind: FolderKind, CreatedAt: created, Tags: base}
}

func TestAssembleKeepsNewestPerDTag(t *testing.T) {
	pk := "aa"
	events := []*nostr.Event{
		folderEvent("bloom-folder:music", 100, nostr.Tag{"name", "Old"}),
		folderEvent("bloom-folder:music", 200, nostr.Tag{"name", "New"}),
		folderEvent("bloom-folder:photos", 150),
	}
	got := assemble(events, nil, pk)
	if len(got) != 2 {
		t.Fatalf("got %d folders, want 2", len(got))
	}
	byPath := map[string]Folder{}
	for _, f := range got {
		byPath[f.Path] = f
	}
	if byPath["music"].Name != "New" {
		t.Errorf("music name = %q, want New (newest event wins)", byPath["music"].Name)
	}
}

func TestAssembleAppliesDeletion(t *testing.T) {
	pk := "aa"
	events := []*nostr.Event{
		folderEvent("bloom-folder:music", 100),
		folderEvent("bloom-folder:photos", 100),
	}
	// Delete the music folder's address, newer than the folder event.
	del := &nostr.Event{Kind: 5, CreatedAt: 150, Tags: nostr.Tags{
		{"a", "30000:aa:bloom-folder:music"},
	}}
	got := assemble(events, []*nostr.Event{del}, pk)
	if len(got) != 1 || got[0].Path != "photos" {
		t.Fatalf("got %v, want only [photos] after deleting music", got)
	}
}

func TestAssembleDeletionOlderThanRecreateIsIgnored(t *testing.T) {
	pk := "aa"
	// Folder recreated (created_at 200) AFTER a deletion (created_at 150) → survives.
	events := []*nostr.Event{folderEvent("bloom-folder:music", 200)}
	del := &nostr.Event{Kind: 5, CreatedAt: 150, Tags: nostr.Tags{{"a", "30000:aa:bloom-folder:music"}}}
	got := assemble(events, []*nostr.Event{del}, pk)
	if len(got) != 1 {
		t.Fatalf("recreated folder should survive an older deletion, got %v", got)
	}
}
