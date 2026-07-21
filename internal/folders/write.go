package folders

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// EncodePath escapes a folder path for the d-tag the way Bloom does
// (encodeURIComponent: "/" -> %2F, " " -> %20). ParseFolder's PathUnescape is
// the exact inverse.
func EncodePath(path string) string { return url.PathEscape(strings.Trim(path, "/")) }

// Address is the addressable-event coordinate (kind:pubkey:d) for this folder.
func (f Folder) Address(pubkey string) string {
	return fmt.Sprintf("%d:%s:%s", FolderKind, pubkey, f.Identifier)
}

// Subtree returns the folder at path plus every descendant folder, the set a
// recursive delete must remove. path must be a real folder path (not "").
func Subtree(fs []Folder, path string) []Folder {
	path = strings.Trim(path, "/")
	if path == "" {
		return nil
	}
	prefix := path + "/"
	var out []Folder
	for _, f := range fs {
		if f.Path == path || strings.HasPrefix(f.Path, prefix) {
			out = append(out, f)
		}
	}
	return out
}

// HasFile reports whether sha is a member of the folder.
func (f *Folder) HasFile(sha string) bool {
	return slices.Contains(f.SHAs, strings.ToLower(sha))
}
