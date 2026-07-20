// Package folders parses Bloom's folder lists: NIP-51 addressable lists (kind
// 30000) with d="bloom-folder:<url-encoded path>". Member blob hashes live in
// `x` tags, per-file name hints in ["bloom","file",sha,json] tags, the folder
// name in a `name` tag, and visibility in ["bloom","visibility",...]. These are
// Bloom-proprietary semantics on a generic kind; the tag names are on-wire
// identifiers shared with existing data, so they are preserved verbatim.
//
// Ported from src/nostr/folders.ts. This file is the pure parsing/selection
// logic; relay fetch and client-side NIP-09 deletion handling live alongside it
// in fetch.go.
package folders

import (
	"encoding/json"
	"net/url"
	"sort"
	"strings"

	"github.com/nbd-wtf/go-nostr"
)

const (
	// FolderKind is the NIP-51 addressable list kind folders ride on.
	FolderKind = 30000
	// FolderPrefix is the on-wire d-tag prefix. DO NOT rename, it identifies
	// existing folders on relays and is shared with the Bloom client.
	FolderPrefix = "bloom-folder:"
	rootID       = FolderPrefix + "__root__"
)

// FolderFile is a member blob with an optional display name.
type FolderFile struct {
	SHA  string
	Name string
}

// Folder is one parsed folder list.
type Folder struct {
	Path        string // "" for the root folder
	Identifier  string // the raw d-tag, e.g. "bloom-folder:Music"
	Name        string
	SHAs        []string
	Files       []FolderFile
	Visibility  string // "public" | "private"
	SharePolicy string // "all" (default, shareable) | "none" (not shareable)
	Color       string // Finder-style tag color preset (drive folders only); "" = none
	Emoji       string // custom folder icon, one unicode emoji (drive folders only); "" = default glyph
	// Raw is the source event, kept so edits (rename/move) republish a modified
	// copy of the *original* tags, preserving folder/share-policy and any other
	// tags the parser doesn't model. nil for synthesised folders.
	Raw *nostr.Event
}

func safeDecode(s string) string {
	// url.PathUnescape matches decodeURIComponent for our inputs: it decodes
	// %XX but (unlike QueryUnescape) leaves '+' untouched.
	if d, err := url.PathUnescape(s); err == nil {
		return d
	}
	return s
}

func deriveName(path string) string {
	if path == "" {
		return "Home"
	}
	last := ""
	for _, seg := range strings.Split(path, "/") {
		if seg != "" {
			last = seg
		}
	}
	if last == "" {
		return "Home"
	}
	return last
}

func firstTagValue(tags nostr.Tags, key string) string {
	for _, t := range tags {
		if len(t) >= 2 && t[0] == key {
			return t[1]
		}
	}
	return ""
}

// ParseFolder converts a kind-30000 event into a Folder, or nil if the event is
// not a bloom-folder list (e.g. the private library or a mute list).
func ParseFolder(ev *nostr.Event) *Folder {
	id := firstTagValue(ev.Tags, "d")
	if id == "" || !strings.HasPrefix(id, FolderPrefix) {
		return nil
	}

	path := ""
	if id != rootID {
		path = safeDecode(strings.TrimPrefix(id, FolderPrefix))
	}

	name := strings.TrimSpace(firstTagValue(ev.Tags, "name"))
	if name == "" {
		name = strings.TrimSpace(ev.Content)
	}
	if name == "" {
		name = deriveName(path)
	}

	var shas []string
	for _, t := range ev.Tags {
		if len(t) >= 2 && t[0] == "x" && t[1] != "" {
			shas = append(shas, strings.ToLower(t[1]))
		}
	}

	var files []FolderFile
	for _, t := range ev.Tags {
		if len(t) < 3 || t[0] != "bloom" || t[1] != "file" {
			continue
		}
		f := FolderFile{SHA: strings.ToLower(t[2])}
		if len(t) >= 4 {
			var hint struct {
				Name string `json:"name"`
			}
			if json.Unmarshal([]byte(t[3]), &hint) == nil {
				if n := strings.TrimSpace(hint.Name); n != "" {
					f.Name = n
				}
			}
		}
		files = append(files, f)
	}

	visibility := "private"
	for _, t := range ev.Tags {
		if len(t) >= 3 && t[0] == "bloom" && t[1] == "visibility" {
			if strings.ToLower(t[2]) == "public" {
				visibility = "public"
			}
			break
		}
	}

	sharePolicy := "all"
	for _, t := range ev.Tags {
		if len(t) >= 3 && t[0] == "bloom" && t[1] == "share-policy" {
			if v := strings.ToLower(strings.TrimSpace(t[2])); v != "" {
				sharePolicy = v
			}
			break
		}
	}

	return &Folder{
		Path:        path,
		Identifier:  id,
		Name:        name,
		SHAs:        shas,
		Files:       files,
		Visibility:  visibility,
		SharePolicy: sharePolicy,
		Raw:         ev,
	}
}

// Shareable reports whether this folder may be turned into a share link. Only an
// explicit "none" policy blocks it; anything else (including the "all" default or
// an unknown Bloom value) is shareable.
func (f Folder) Shareable() bool { return f.SharePolicy != "none" }

// BuildNameMap unions every folder's file-name hints into sha256 -> filename.
func BuildNameMap(fs []Folder) map[string]string {
	m := map[string]string{}
	for _, f := range fs {
		for _, file := range f.Files {
			if file.Name != "" {
				if _, ok := m[file.SHA]; !ok {
					m[file.SHA] = file.Name
				}
			}
		}
	}
	return m
}

// ChildFolders returns the folders that are direct children of path ("" = root).
func ChildFolders(fs []Folder, path string) []Folder {
	prefix := ""
	if path != "" {
		prefix = path + "/"
	}
	var out []Folder
	for _, f := range fs {
		if f.Path == path || f.Path == "" {
			continue
		}
		if !strings.HasPrefix(f.Path, prefix) {
			continue
		}
		rest := f.Path[len(prefix):]
		if rest != "" && !strings.Contains(rest, "/") {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// FolderAt returns the folder at an exact path, if present.
func FolderAt(fs []Folder, path string) *Folder {
	for i := range fs {
		if fs[i].Path == path {
			return &fs[i]
		}
	}
	return nil
}
