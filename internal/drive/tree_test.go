package drive

import (
	"reflect"
	"testing"
)

// a (folder, root) > b (folder) > f (file); g (file, root); o (file, missing parent).
func sampleNodes() map[string]Node {
	return map[string]Node{
		"a": {Type: TypeFolder, Name: "a", Parent: Root},
		"b": {Type: TypeFolder, Name: "b", Parent: "a"},
		"f": {Type: TypeFile, Name: "f.txt", Parent: "b"},
		"g": {Type: TypeFile, Name: "g.txt", Parent: Root},
		"o": {Type: TypeFile, Name: "orphan.txt", Parent: "gone"},
	}
}

func TestBuildTreeChildrenAndOrphans(t *testing.T) {
	tr := BuildTree(sampleNodes())

	// Root holds a, g, and the orphan o (its missing parent reparents it to root).
	if got, want := tr.Children(Root), []string{"a", "g", "o"}; !reflect.DeepEqual(got, want) {
		t.Errorf("root children = %v, want %v", got, want)
	}
	if got, want := tr.Children("a"), []string{"b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("a children = %v, want %v", got, want)
	}
	if got, want := tr.Children("b"), []string{"f"}; !reflect.DeepEqual(got, want) {
		t.Errorf("b children = %v, want %v", got, want)
	}
}

func TestPathDerivation(t *testing.T) {
	tr := BuildTree(sampleNodes())
	for id, want := range map[string]string{
		"a": "a",
		"b": "a/b",
		"f": "a/b/f.txt",
		"g": "g.txt",
		"o": "orphan.txt", // orphan sits at root
	} {
		if got := tr.Path(id); got != want {
			t.Errorf("Path(%q) = %q, want %q", id, got, want)
		}
	}
}

// A file pointing at another file as parent is reparented to root (files aren't
// folders), so it doesn't hide under a non-folder.
func TestNonFolderParentReparents(t *testing.T) {
	nodes := map[string]Node{
		"file": {Type: TypeFile, Name: "a.txt", Parent: Root},
		"kid":  {Type: TypeFile, Name: "b.txt", Parent: "file"},
	}
	tr := BuildTree(nodes)
	root := tr.Children(Root)
	if len(root) != 2 {
		t.Errorf("both files should sit at root, got %v", root)
	}
}

func TestChildFoldersAndFiles(t *testing.T) {
	tr := BuildTree(sampleNodes())

	folders := tr.ChildFolders(Root)
	if len(folders) != 1 || folders[0].ID != "a" {
		t.Errorf("root folders = %+v, want [a]", folders)
	}
	files := tr.ChildFiles(Root)
	// g (file) + o (orphan file reparented to root); a is a folder, excluded.
	if len(files) != 2 {
		t.Errorf("root files = %+v, want g and o", files)
	}
	for _, f := range files {
		if f.Node.Type != TypeFile {
			t.Errorf("ChildFiles returned a non-file: %+v", f)
		}
	}
	if bf := tr.ChildFiles("b"); len(bf) != 1 || bf[0].ID != "f" {
		t.Errorf("b files = %+v, want [f]", bf)
	}
}

func TestFileHashes(t *testing.T) {
	nodes := map[string]Node{
		"a": {Type: TypeFolder, Name: "a", Parent: Root},
		"f": {Type: TypeFile, Name: "f", Parent: "a", BlobHash: "h1"},
		"g": {Type: TypeFile, Name: "g", Parent: Root, BlobHash: "h2"},
		"n": {Type: TypeFile, Name: "n", Parent: Root}, // no blob hash: skipped
	}
	got := BuildTree(nodes).FileHashes()
	if len(got) != 2 || !got["h1"] || !got["h2"] {
		t.Errorf("FileHashes = %v, want {h1,h2}", got)
	}
}

// A corrupt parent cycle must not hang Path.
func TestPathCycleSafe(t *testing.T) {
	nodes := map[string]Node{
		"x": {Type: TypeFolder, Name: "x", Parent: "y"},
		"y": {Type: TypeFolder, Name: "y", Parent: "x"},
	}
	tr := BuildTree(nodes)
	_ = tr.Path("x") // must return, not loop forever
	_ = tr.Path("y")
}
