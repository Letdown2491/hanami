package drive

import (
	"sort"
	"strings"
)

// Tree is an assembled drive: all nodes by id, with children indexed by parent id.
// A node whose parent does not resolve to a live folder is reparented to Root, so
// orphans (e.g. a file whose folder was deleted) surface at the top rather than
// vanishing. All lookups are cycle-safe against corrupt/hostile parent links.
type Tree struct {
	nodes    map[string]Node
	children map[string][]string // parent id (or Root) -> child ids, stable order
}

// resolvedParent returns the effective parent of a node: its declared parent if
// that resolves to a live folder, else Root.
func resolvedParent(nodes map[string]Node, n Node) string {
	if n.Parent == "" || n.Parent == Root {
		return Root
	}
	if p, ok := nodes[n.Parent]; !ok || p.Type != TypeFolder {
		return Root
	}
	return n.Parent
}

// BuildTree indexes a set of nodes (id -> node) into a navigable tree. Child lists
// are ordered by id for stability; callers sort for display.
func BuildTree(nodes map[string]Node) *Tree {
	t := &Tree{nodes: nodes, children: map[string][]string{}}
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		parent := resolvedParent(nodes, nodes[id])
		t.children[parent] = append(t.children[parent], id)
	}
	return t
}

// Get returns a node by id.
func (t *Tree) Get(id string) (Node, bool) {
	n, ok := t.nodes[id]
	return n, ok
}

// Nodes returns all nodes by id. Read-only: callers must not mutate the map.
func (t *Tree) Nodes() map[string]Node { return t.nodes }

// Children returns the child ids of a folder (or of Root), in stable order.
func (t *Tree) Children(parentID string) []string {
	return t.children[parentID]
}

// Child is a node paired with its id, for scoped listings.
type Child struct {
	ID   string
	Node Node
}

// ChildFolders returns the folder children of a parent (or Root), stable order.
func (t *Tree) ChildFolders(parentID string) []Child {
	var out []Child
	for _, id := range t.children[parentID] {
		if n := t.nodes[id]; n.Type == TypeFolder {
			out = append(out, Child{ID: id, Node: n})
		}
	}
	return out
}

// ChildFiles returns the file children of a parent (or Root), stable order.
func (t *Tree) ChildFiles(parentID string) []Child {
	var out []Child
	for _, id := range t.children[parentID] {
		if n := t.nodes[id]; n.Type == TypeFile {
			out = append(out, Child{ID: id, Node: n})
		}
	}
	return out
}

// FileHashes returns the set of blob hashes referenced by all file nodes. Used to
// compute unindexed blobs (bytes on a server with no drive node): the library's
// /list hashes minus this set.
func (t *Tree) FileHashes() map[string]bool {
	out := map[string]bool{}
	for _, n := range t.nodes {
		if n.Type == TypeFile && n.BlobHash != "" {
			out[n.BlobHash] = true
		}
	}
	return out
}

// Path returns a node's derived virtual path: the names from the root down to and
// including the node, joined by "/". Root's path is "". Cycle-safe (a corrupt
// parent cycle stops rather than looping).
func (t *Tree) Path(id string) string {
	var segs []string
	seen := map[string]bool{}
	cur := id
	for cur != "" && cur != Root && !seen[cur] {
		seen[cur] = true
		n, ok := t.nodes[cur]
		if !ok {
			break
		}
		segs = append([]string{n.Name}, segs...)
		cur = resolvedParent(t.nodes, n) // Root once we reach the top or an orphan
	}
	return strings.Join(segs, "/")
}
