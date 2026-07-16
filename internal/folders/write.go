package folders

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/nbd-wtf/go-nostr"
)

// EncodePath escapes a folder path for the d-tag the way Bloom does
// (encodeURIComponent: "/" -> %2F, " " -> %20). ParseFolder's PathUnescape is
// the exact inverse.
func EncodePath(path string) string { return url.PathEscape(strings.Trim(path, "/")) }

// NewFolderEvent builds a fresh kind-30000 bloom-folder event for a path. The
// display name is the last path segment; visibility defaults to private with an
// "all" share-policy, matching what the Bloom client writes. No members yet.
func NewFolderEvent(path string) nostr.Event {
	path = strings.Trim(path, "/")
	id := rootID
	tags := nostr.Tags{}
	if path != "" {
		id = FolderPrefix + EncodePath(path)
		tags = append(tags, nostr.Tag{"d", id}, nostr.Tag{"folder", path})
	} else {
		tags = append(tags, nostr.Tag{"d", id})
	}
	tags = append(tags,
		nostr.Tag{"name", deriveName(path)},
		nostr.Tag{"bloom", "visibility", "private"},
		nostr.Tag{"bloom", "share-policy", "all"},
	)
	return nostr.Event{Kind: FolderKind, Tags: tags}
}

// DeleteEvent builds the NIP-09 (kind 5) deletion for a folder address.
func DeleteEvent(pubkey, identifier string) nostr.Event {
	return nostr.Event{
		Kind: 5,
		Tags: nostr.Tags{
			{"a", fmt.Sprintf("%d:%s:%s", FolderKind, pubkey, identifier)},
			{"k", strconv.Itoa(FolderKind)},
		},
	}
}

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

// MovedPath maps a folder path inside the subtree rooted at oldRoot to its path
// after that subtree is relocated to newBase. oldRoot and path are real folder
// paths (path == oldRoot or a descendant of it); newBase is the subtree root's
// destination. E.g. MovedPath("Music/Rock", "Archive/Rock", "Music/Rock/Live")
// == "Archive/Rock/Live".
func MovedPath(oldRoot, newBase, path string) string {
	oldRoot = strings.Trim(oldRoot, "/")
	newBase = strings.Trim(newBase, "/")
	suffix := strings.TrimPrefix(strings.Trim(path, "/"), oldRoot) // "" or "/rest"
	return strings.Trim(newBase+suffix, "/")
}

// RepathEvent builds a copy of a folder's event re-addressed at newPath: the
// d-tag becomes bloom-folder:<encoded newPath> and the folder tag becomes
// newPath, while every member (x), name hint, display name, visibility and
// share-policy tag is preserved (EditEvent clones the original tags). Returns
// ok=false for a synthesised folder (no source event) or an empty newPath (the
// root address can't be a moved folder); the caller reconstructs those.
func RepathEvent(f Folder, newPath string) (nostr.Event, bool) {
	newPath = strings.Trim(newPath, "/")
	if newPath == "" {
		return nostr.Event{}, false
	}
	return f.EditEvent(func(tags *nostr.Tags) {
		setTag(tags, "d", FolderPrefix+EncodePath(newPath))
		setTag(tags, "folder", newPath)
	})
}

// RenameEvent re-addresses a folder to newPath AND overwrites its display-name
// tag with newName. It's RepathEvent for the renamed folder itself: because the
// name lives in its own "name" tag (read before the path leaf), a pure repath
// would keep the old label, so a rename must set both. Descendants of a renamed
// folder still use RepathEvent (only their path shifts, their names are their
// own leaves). Same ok=false contract as RepathEvent.
func RenameEvent(f Folder, newPath, newName string) (nostr.Event, bool) {
	newPath = strings.Trim(newPath, "/")
	if newPath == "" {
		return nostr.Event{}, false
	}
	return f.EditEvent(func(tags *nostr.Tags) {
		setTag(tags, "d", FolderPrefix+EncodePath(newPath))
		setTag(tags, "folder", newPath)
		setTag(tags, "name", newName)
	})
}

// setTag sets the two-element tag [key,val], replacing the first existing tag
// with that key or appending one if none exists.
func setTag(tags *nostr.Tags, key, val string) {
	for i, t := range *tags {
		if len(t) >= 1 && t[0] == key {
			(*tags)[i] = nostr.Tag{key, val}
			return
		}
	}
	*tags = append(*tags, nostr.Tag{key, val})
}

// SetSharePolicy sets the folder's ["bloom","share-policy",policy] tag, replacing
// any existing one. "none" blocks share links; "all" is the default.
func SetSharePolicy(tags *nostr.Tags, policy string) {
	for i, t := range *tags {
		if len(t) >= 2 && t[0] == "bloom" && t[1] == "share-policy" {
			(*tags)[i] = nostr.Tag{"bloom", "share-policy", policy}
			return
		}
	}
	*tags = append(*tags, nostr.Tag{"bloom", "share-policy", policy})
}

// EditEvent returns a copy of the folder's source event with edit applied to a
// cloned tag set, ready to re-sign and publish. Because it starts from the
// original tags, every tag the parser doesn't model (folder, share-policy, …)
// is preserved. Returns ok=false when the folder has no source event, so a
// caller never rebuilds a folder from a lossy parse.
func (f Folder) EditEvent(edit func(tags *nostr.Tags)) (ev nostr.Event, ok bool) {
	if f.Raw == nil {
		return nostr.Event{}, false
	}
	tags := make(nostr.Tags, len(f.Raw.Tags))
	for i, t := range f.Raw.Tags {
		tags[i] = append(nostr.Tag(nil), t...)
	}
	edit(&tags)
	return nostr.Event{Kind: FolderKind, Content: f.Raw.Content, Tags: tags}, true
}

// HasFile reports whether sha is a member of the folder.
func (f *Folder) HasFile(sha string) bool {
	return slices.Contains(f.SHAs, strings.ToLower(sha))
}

// SetName sets (or, with an empty name, clears) the display-name hint for sha
// on a tag set, preserving any other JSON fields Bloom stored in the hint and
// ensuring the file is a member (has an x tag).
func SetName(tags *nostr.Tags, sha, name string) {
	sha = strings.ToLower(sha)
	name = strings.TrimSpace(name)
	ensureMember(tags, sha)

	// Update an existing ["bloom","file",sha,json] hint in place.
	for i, t := range *tags {
		if len(t) >= 3 && t[0] == "bloom" && t[1] == "file" && strings.ToLower(t[2]) == sha {
			(*tags)[i] = writeHint(t, name)
			return
		}
	}
	if name != "" {
		hint, _ := json.Marshal(map[string]string{"name": name})
		*tags = append(*tags, nostr.Tag{"bloom", "file", sha, string(hint)})
	}
}

// AddMember adds sha to the folder (an x tag) with an optional display name.
func AddMember(tags *nostr.Tags, sha, name string) {
	sha = strings.ToLower(sha)
	ensureMember(tags, sha)
	if strings.TrimSpace(name) != "" {
		SetName(tags, sha, name)
	}
}

// RemoveMember drops sha's x tag and any bloom-file hint for it.
func RemoveMember(tags *nostr.Tags, sha string) {
	sha = strings.ToLower(sha)
	*tags = slices.DeleteFunc(*tags, func(t nostr.Tag) bool {
		if len(t) >= 2 && t[0] == "x" && strings.ToLower(t[1]) == sha {
			return true
		}
		return len(t) >= 3 && t[0] == "bloom" && t[1] == "file" && strings.ToLower(t[2]) == sha
	})
}

func ensureMember(tags *nostr.Tags, sha string) {
	for _, t := range *tags {
		if len(t) >= 2 && t[0] == "x" && strings.ToLower(t[1]) == sha {
			return
		}
	}
	*tags = append(*tags, nostr.Tag{"x", sha})
}

// writeHint sets/clears the "name" key inside a bloom-file tag's JSON while
// keeping any other keys. If clearing the name leaves the hint empty, it drops
// the JSON element (the x tag still carries membership).
func writeHint(t nostr.Tag, name string) nostr.Tag {
	obj := map[string]json.RawMessage{}
	if len(t) >= 4 && t[3] != "" {
		_ = json.Unmarshal([]byte(t[3]), &obj)
	}
	if name == "" {
		delete(obj, "name")
	} else {
		nb, _ := json.Marshal(name)
		obj["name"] = nb
	}
	out := nostr.Tag{"bloom", "file", strings.ToLower(t[2])}
	if len(obj) > 0 {
		j, _ := json.Marshal(obj)
		out = append(out, string(j))
	}
	return out
}
