package dashboard

import (
	"sort"

	"hanami/internal/drive"
	"hanami/internal/folders"
	"hanami/internal/library"
	"hanami/internal/privatelist"
)

// driveModel converts an assembled drive tree into the legacy view types the
// existing render path consumes (Model 2: the drive is the source of truth, but
// serveLibrary keeps rendering folders.Folder / privatelist.PrivateEntry). It
// returns:
//   - the folder list (one folders.Folder per folder node; hierarchy carried by
//     the derived Path, folder ops keyed by the node id in Identifier),
//   - the private-file list (one PrivateEntry per private file node; the per-file
//     key/nonce pass straight through as base64, matching privblob), and
//   - public-file metadata by blob hash (name/type/size/dim/alt/servers). Its keys
//     are exactly the PUBLIC hashes the drive knows, so the caller keeps only those
//     /list items in the main view (the rest are Unindexed), and it feeds the view
//     public names + dimensions without the retired kind:30065 events.
func driveModel(tree *drive.Tree) ([]folders.Folder, privatelist.PrivateList, map[string]privatelist.FileMeta) {
	var fl []folders.Folder
	var priv privatelist.PrivateList
	pubMeta := map[string]privatelist.FileMeta{}
	if tree == nil {
		return fl, priv, pubMeta
	}

	nodes := tree.Nodes()
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	for _, id := range ids {
		n := nodes[id]
		switch n.Type {
		case drive.TypeFolder:
			f := folders.Folder{
				Path:        tree.Path(id),
				Identifier:  id,
				Name:        n.Name,
				Visibility:  "private",
				SharePolicy: n.SharePolicy,
				Color:       n.Color,
				Emoji:       n.Emoji,
			}
			if f.SharePolicy == "" {
				f.SharePolicy = "all"
			}
			for _, c := range tree.ChildFiles(id) {
				f.SHAs = append(f.SHAs, c.Node.BlobHash)
				f.Files = append(f.Files, folders.FolderFile{SHA: c.Node.BlobHash, Name: c.Node.Name})
			}
			fl = append(fl, f)
		case drive.TypeFile:
			var size *int64
			if n.Size > 0 {
				s := n.Size
				size = &s
			}
			if n.Public {
				if n.BlobHash != "" {
					pubMeta[n.BlobHash] = privatelist.FileMeta{
						SHA256: n.BlobHash, Name: n.Name, Type: n.MIME, Size: size,
						Dim: n.Dim, Alt: n.Alt, Servers: n.Servers, UploadedAt: n.UploadedAt,
					}
				}
				continue
			}
			priv.Entries = append(priv.Entries, privatelist.PrivateEntry{
				SHA256:     n.BlobHash,
				Name:       n.Name,
				Type:       n.MIME,
				Size:       size,
				FolderPath: tree.Path(n.Parent),
				Servers:    n.Servers, // placement hint, so the private blob stays locatable
				PlainSHA:   n.PlainSHA,
				Dim:        n.Dim,
				Alt:        n.Alt,
				Encryption: driveEncryption(n),
			})
		}
	}
	return fl, priv, pubMeta
}

// driveEncryption builds the private-file Encryption from a node, or nil when the
// node carries no key (a corrupt/incomplete entry), so a keyless node isn't
// presented as an openable-but-undecryptable private file.
func driveEncryption(n drive.Node) *privatelist.Encryption {
	// A missing key (corrupt/incomplete), or an encryption-format version this build
	// doesn't understand (encv > 1), means we can't decrypt it, so don't present it as
	// an openable private file. A future encv:2 blob thus reads as "unsupported" here
	// rather than being fed to the v1 segmenter and failing a tag check.
	if n.BlobKey == "" || n.Encv > 1 {
		return nil
	}
	return &privatelist.Encryption{Algorithm: "aes-gcm", Key: n.BlobKey, IV: n.BlobNonce}
}

// keepDriveBlobs splits a /list library into the blobs the drive knows (public
// hashes plus private-entry ciphertext hashes) and the rest. The main view shows
// only drive files (Model 2); the leftovers are "unindexed", bytes on a server
// with no drive node (an interop upload, or not-yet-migrated), surfaced separately
// by the Unindexed view.
func keepDriveBlobs(lib library.Library, priv privatelist.PrivateList, public map[string]bool) (library.Library, []library.Item) {
	known := make(map[string]bool, len(public)+len(priv.Entries))
	for h := range public {
		known[h] = true
	}
	for _, e := range priv.Entries {
		known[e.SHA256] = true
	}
	kept := make([]library.Item, 0, len(lib.Items))
	var unindexed []library.Item
	for _, it := range lib.Items {
		if known[it.SHA256] {
			kept = append(kept, it)
		} else {
			unindexed = append(unindexed, it)
		}
	}
	lib.Items = kept
	lib.TotalBlobs = len(kept)
	return lib, unindexed
}
