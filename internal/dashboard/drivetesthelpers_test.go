package dashboard

import (
	"strconv"
	"strings"

	"hanami/internal/drive"
	"hanami/internal/folders"
	"hanami/internal/privatelist"
)

// testFolderNodeID returns the drive node id driveTreeFromLegacy assigns to a folder
// path, so a handler test can POST the id of a folder it seeded.
func testFolderNodeID(path string) string { return "f:" + strings.Trim(path, "/") }

// driveTreeFromLegacy builds an in-memory drive tree equivalent to the given legacy-shaped
// folders + private list, so drive-only view/handler tests can inject a drive via
// d.WithDrive(driveTreeFromLegacy(fs, pl)) and keep their existing assertions. driveModel
// over the returned tree reproduces the same folders/private/pubMeta the test declared.
func driveTreeFromLegacy(fs []folders.Folder, pl privatelist.PrivateList) *drive.Tree {
	nodes := map[string]drive.Node{}
	fid := func(path string) string { return "f:" + strings.Trim(path, "/") }

	// Folder nodes, keyed by path; ancestors are synthesized so a deep path resolves.
	var ensure func(path string)
	ensure = func(path string) {
		path = strings.Trim(path, "/")
		if path == "" {
			return
		}
		if _, ok := nodes[fid(path)]; ok {
			return
		}
		parent := drive.Root
		name := path
		if i := strings.LastIndex(path, "/"); i >= 0 {
			ensure(path[:i])
			parent = fid(path[:i])
			name = path[i+1:]
		}
		nodes[fid(path)] = drive.Node{Type: drive.TypeFolder, Name: name, Parent: parent}
	}
	for _, f := range fs {
		ensure(f.Path)
		n := nodes[fid(f.Path)]
		if f.Name != "" {
			n.Name = f.Name
		}
		n.SharePolicy, n.Color, n.Emoji = f.SharePolicy, f.Color, f.Emoji
		nodes[fid(f.Path)] = n
	}

	// Public file nodes from folder membership.
	nameFor := func(f folders.Folder, sha string) string {
		for _, ff := range f.Files {
			if ff.SHA == sha {
				return ff.Name
			}
		}
		return ""
	}
	seq := 0
	for _, f := range fs {
		parent := drive.Root
		if strings.Trim(f.Path, "/") != "" {
			parent = fid(f.Path)
		}
		for _, sha := range f.SHAs {
			seq++
			nodes["pub:"+strconv.Itoa(seq)] = drive.Node{
				Type: drive.TypeFile, Public: true, BlobHash: sha, Name: nameFor(f, sha), Parent: parent,
			}
		}
	}

	// Private file nodes.
	for _, e := range pl.Entries {
		parent := drive.Root
		if strings.Trim(e.FolderPath, "/") != "" {
			ensure(e.FolderPath)
			parent = fid(e.FolderPath)
		}
		var size int64
		if e.Size != nil {
			size = *e.Size
		}
		n := drive.Node{
			Type: drive.TypeFile, Public: false, BlobHash: e.SHA256, Name: e.Name,
			MIME: e.Type, Size: size, Parent: parent, PlainSHA: e.PlainSHA, Dim: e.Dim, Alt: e.Alt, Servers: e.Servers,
		}
		if e.Encryption != nil {
			n.BlobKey, n.BlobNonce = e.Encryption.Key, e.Encryption.IV
		}
		nodes["priv:"+e.SHA256] = n
	}

	return drive.BuildTree(nodes)
}
