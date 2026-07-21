package dashboard

import (
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/drive"
)

func fn(t drive.NodeType, name, parent, blob string, ts nostr.Timestamp) fetchedNode {
	return fetchedNode{node: drive.Node{Type: t, Name: name, Parent: parent, BlobHash: blob}, ts: ts}
}

// Two migrations left a duplicate "Docs" folder at root, each holding the same file blob.
// The plan must keep the newer folder, merge the older one's children into it, and drop
// the duplicate file, losing nothing.
func TestPlanDedupMergesDuplicateFolder(t *testing.T) {
	raw := map[string]fetchedNode{
		"fOld": fn(drive.TypeFolder, "Docs", drive.Root, "", 100),
		"fNew": fn(drive.TypeFolder, "Docs", drive.Root, "", 200),
		"aOld": fn(drive.TypeFile, "a.pdf", "fOld", "hashA", 100), // dup of aNew (same blob, same folder path)
		"aNew": fn(drive.TypeFile, "a.pdf", "fNew", "hashA", 200),
		"bOld": fn(drive.TypeFile, "b.pdf", "fOld", "hashB", 100), // unique: must survive, reparented to fNew
	}
	p := planDedup(raw)

	if len(p.Merges) != 1 || p.Merges[0].Keep != "fNew" {
		t.Fatalf("want one merge keeping fNew, got %+v", p.Merges)
	}
	// The duplicate file (aOld) is dropped; the unique file (bOld) is not.
	tomb := map[string]bool{}
	for _, id := range p.Tombstone {
		tomb[id] = true
	}
	if !tomb["fOld"] {
		t.Error("redundant folder fOld should be tombstoned")
	}
	if !tomb["aOld"] {
		t.Error("duplicate file aOld should be tombstoned")
	}
	if tomb["bOld"] || tomb["aNew"] || tomb["fNew"] {
		t.Errorf("kept nodes must not be tombstoned: %v", p.Tombstone)
	}
	// bOld must be reparented off the dead fOld onto canonical fNew.
	var bReparent string
	for _, rp := range p.Reparents {
		if rp.ID == "bOld" {
			bReparent = rp.NewParent
		}
	}
	if bReparent != "fNew" {
		t.Errorf("bOld should reparent to fNew, got %q", bReparent)
	}
}

// The same blob legitimately filed in two different folders must be kept in both.
func TestPlanDedupKeepsCrossFolderBlob(t *testing.T) {
	raw := map[string]fetchedNode{
		"logos": fn(drive.TypeFolder, "Logos", drive.Root, "", 100),
		"walls": fn(drive.TypeFolder, "Wallpapers", drive.Root, "", 100),
		"l1":    fn(drive.TypeFile, "logo.png", "logos", "sameHash", 100),
		"w1":    fn(drive.TypeFile, "logo.png", "walls", "sameHash", 100),
	}
	p := planDedup(raw)
	if len(p.Tombstone) != 0 || len(p.FileDups) != 0 {
		t.Fatalf("cross-folder same blob must be preserved, got tombstones=%v filedups=%+v", p.Tombstone, p.FileDups)
	}
}

// A destroyed parent folder leaves orphans: a file whose blob is also in the live tree
// is debris (dropped); a file with a unique blob is kept at root; an orphan folder left
// empty after its debris is removed is dropped, but one holding unique content stays.
func TestPlanDedupOrphanSweep(t *testing.T) {
	raw := map[string]fetchedNode{
		"live":     fn(drive.TypeFolder, "Live", drive.Root, "", 100),
		"liveFile": fn(drive.TypeFile, "x", "live", "hashDup", 100), // rooted; its blob is "live"
		// Orphan subtree: parent "phantom" is not in the set (destroyed).
		"orphA":    fn(drive.TypeFolder, "OrphA", "phantom", "", 100),
		"debris":   fn(drive.TypeFile, "x", "orphA", "hashDup", 90), // blob-dup of liveFile -> dropped
		"orphB":    fn(drive.TypeFolder, "OrphB", "phantom", "", 100),
		"uniqFile": fn(drive.TypeFile, "u", "orphB", "hashUnique", 90), // unique -> kept, so orphB kept
	}
	p := planDedup(raw)
	tomb := map[string]bool{}
	for _, id := range p.Tombstone {
		tomb[id] = true
	}
	if !tomb["debris"] {
		t.Error("orphaned blob-duplicate 'debris' should be dropped")
	}
	if !tomb["orphA"] {
		t.Error("orphan folder 'orphA' left empty should be dropped")
	}
	if tomb["uniqFile"] || tomb["orphB"] || tomb["liveFile"] || tomb["live"] {
		t.Errorf("unique/live content must be kept, tombstones=%v", p.Tombstone)
	}
}

// A clean drive (no duplicate paths, no same-folder blob collisions) yields an empty plan.
func TestPlanDedupCleanDriveNoop(t *testing.T) {
	raw := map[string]fetchedNode{
		"f": fn(drive.TypeFolder, "A", drive.Root, "", 100),
		"x": fn(drive.TypeFile, "x", "f", "h1", 100),
		"y": fn(drive.TypeFile, "y", drive.Root, "h2", 100),
	}
	p := planDedup(raw)
	if len(p.Merges)+len(p.FileDups)+len(p.Reparents)+len(p.Tombstone) != 0 {
		t.Fatalf("clean drive should produce an empty plan, got %+v", p)
	}
}
