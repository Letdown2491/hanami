package dashboard

import (
	"fmt"
	"log"
	"net/http"
	"sort"

	"hanami/internal/drive"
)

// A dedup-repair collapses the duplicate/overlapping hierarchies a drive can accumulate
// from repeated migrate/reset cycles, without losing content. It is deterministic: every
// instance computing the plan over the same node set gets the same result, so applying it
// on one instance converges them all through the shared drive (relays + vault + peers).

type folderMerge struct {
	Path string
	Keep string
	Drop []string
}

type fileDropGroup struct {
	Path string
	Name string
	Keep string
	Drop []string
}

type reparentOp struct {
	ID        string
	NewParent string
}

type orphanDrop struct {
	ID     string
	Name   string
	Reason string // "blob-dup" (blob already in the rooted tree) or "empty-orphan-folder"
}

type dedupPlan struct {
	Merges      []folderMerge   // duplicate folder paths collapsed to one node
	FileDups    []fileDropGroup // same-folder same-blob file duplicates
	OrphanDrops []orphanDrop    // orphaned debris removed (parent folder was destroyed)
	Reparents   []reparentOp    // kept children moved off a redundant folder onto the canonical one
	Tombstone   []string        // nodes to tombstone: redundant folders + dropped files + orphan debris
}

// planDedup builds a deterministic dedup-repair plan from a set of decrypted drive nodes.
//   - Folders are grouped by their full path; a duplicated path keeps the newest node
//     (created_at, id as tiebreak) and the others are redundant (their children move to
//     the canonical one, then they are tombstoned).
//   - Files are grouped by (canonical parent, blob hash); a same-folder duplicate keeps
//     the newest and drops the rest. A blob that lives in two *different* folders is kept
//     in both, only same-folder duplicates are removed.
//
// Pure: no I/O, so it can be dry-run and reviewed before anything is written.
func planDedup(raw map[string]fetchedNode) dedupPlan {
	nodes := make(map[string]drive.Node, len(raw))
	ts := make(map[string]int64, len(raw))
	for id, fn := range raw {
		nodes[id] = fn.node
		ts[id] = int64(fn.ts)
	}
	tree := drive.BuildTree(nodes)
	// preferred reports whether a should be kept over b: newer wins, id breaks ties, so
	// the choice is stable across instances and runs.
	preferred := func(a, b string) bool {
		if ts[a] != ts[b] {
			return ts[a] > ts[b]
		}
		return a < b
	}

	// 1) Canonical folder per path; the rest redirect to it.
	byPath := map[string][]string{}
	for id, n := range nodes {
		if n.Type == drive.TypeFolder {
			p := tree.Path(id)
			byPath[p] = append(byPath[p], id)
		}
	}
	paths := make([]string, 0, len(byPath))
	for p := range byPath {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	redirect := map[string]string{} // redundant folder id -> canonical id
	var merges []folderMerge
	for _, p := range paths {
		ids := byPath[p]
		if len(ids) < 2 {
			continue
		}
		sort.Slice(ids, func(i, j int) bool { return preferred(ids[i], ids[j]) })
		keep, drop := ids[0], append([]string(nil), ids[1:]...)
		for _, dd := range drop {
			redirect[dd] = keep
		}
		merges = append(merges, folderMerge{Path: p, Keep: keep, Drop: drop})
	}
	canonical := func(id string) string {
		seen := map[string]bool{}
		for redirect[id] != "" && !seen[id] {
			seen[id] = true
			id = redirect[id]
		}
		return id
	}

	// 2) Same-folder same-blob file duplicates (by canonical parent).
	type fkey struct{ parent, hash string }
	groups := map[fkey][]string{}
	for id, n := range nodes {
		if n.Type != drive.TypeFile || redirect[id] != "" || n.BlobHash == "" {
			continue
		}
		k := fkey{canonical(n.Parent), n.BlobHash}
		groups[k] = append(groups[k], id)
	}
	dropped := map[string]bool{}
	var fileDups []fileDropGroup
	keys := make([]fkey, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].parent != keys[j].parent {
			return keys[i].parent < keys[j].parent
		}
		return keys[i].hash < keys[j].hash
	})
	for _, k := range keys {
		ids := groups[k]
		if len(ids) < 2 {
			continue
		}
		sort.Slice(ids, func(i, j int) bool { return preferred(ids[i], ids[j]) })
		keep, drop := ids[0], append([]string(nil), ids[1:]...)
		for _, dd := range drop {
			dropped[dd] = true
		}
		fileDups = append(fileDups, fileDropGroup{Path: tree.Path(k.parent), Name: nodes[keep].Name, Keep: keep, Drop: drop})
	}

	// 3) Orphan sweep. Build the post-merge live set (drop redundant folders + dup files,
	// apply the canonical reparent), then remove debris left by a destroyed parent folder:
	// an orphaned file whose blob already lives in the rooted tree, and an orphaned folder
	// left with no surviving descendant. A genuinely-unique orphan is kept (at root) so no
	// content is lost.
	sim := map[string]drive.Node{}
	for id, n := range nodes {
		if n.Type != drive.TypeFolder && n.Type != drive.TypeFile {
			continue
		}
		if redirect[id] != "" || dropped[id] {
			continue
		}
		nn := n
		nn.Parent = canonical(n.Parent)
		sim[id] = nn
	}
	simTree := drive.BuildTree(sim)
	// rooted reports whether a node's declared-parent chain reaches Root through live
	// folders (so an orphaned subtree, whose top parent was destroyed, is not rooted).
	rooted := func(id string) bool {
		cur := id
		seen := map[string]bool{}
		for {
			if cur == "" || cur == drive.Root {
				return true
			}
			if seen[cur] {
				return false // corrupt parent cycle
			}
			seen[cur] = true
			n, ok := sim[cur]
			if !ok {
				return false // an ancestor folder was destroyed
			}
			if cur != id && n.Type != drive.TypeFolder {
				return false
			}
			cur = n.Parent
		}
	}
	rootedBlobs := map[string]bool{}
	for id, n := range sim {
		if n.Type == drive.TypeFile && n.BlobHash != "" && rooted(id) {
			rootedBlobs[n.BlobHash] = true
		}
	}
	orphanTomb := map[string]bool{}
	var orphanDrops []orphanDrop
	for id, n := range sim {
		if n.Type == drive.TypeFile && n.BlobHash != "" && !rooted(id) && rootedBlobs[n.BlobHash] {
			orphanTomb[id] = true
			orphanDrops = append(orphanDrops, orphanDrop{ID: id, Name: n.Name, Reason: "blob-dup"})
		}
	}
	for changed := true; changed; {
		changed = false
		for id, n := range sim {
			if n.Type != drive.TypeFolder || orphanTomb[id] || rooted(id) {
				continue
			}
			survivor := false
			for _, cid := range simTree.Children(id) {
				if !orphanTomb[cid] {
					survivor = true
					break
				}
			}
			if !survivor {
				orphanTomb[id] = true
				orphanDrops = append(orphanDrops, orphanDrop{ID: id, Name: n.Name, Reason: "empty-orphan-folder"})
				changed = true
			}
		}
	}
	sort.Slice(orphanDrops, func(i, j int) bool { return orphanDrops[i].ID < orphanDrops[j].ID })

	// 4) Reparent kept children off a redundant folder onto the canonical one (skip
	// anything being tombstoned).
	var reparents []reparentOp
	for id, n := range nodes {
		if redirect[id] != "" || dropped[id] || orphanTomb[id] {
			continue
		}
		if n.Type != drive.TypeFolder && n.Type != drive.TypeFile {
			continue
		}
		if n.Parent == "" || n.Parent == drive.Root {
			continue
		}
		if c := canonical(n.Parent); c != n.Parent {
			reparents = append(reparents, reparentOp{ID: id, NewParent: c})
		}
	}
	sort.Slice(reparents, func(i, j int) bool { return reparents[i].ID < reparents[j].ID })

	// 5) Tombstone set: redundant folders + dropped files + orphan debris.
	var tombs []string
	for dd := range redirect {
		tombs = append(tombs, dd)
	}
	for dd := range dropped {
		tombs = append(tombs, dd)
	}
	for dd := range orphanTomb {
		tombs = append(tombs, dd)
	}
	sort.Strings(tombs)

	return dedupPlan{Merges: merges, FileDups: fileDups, OrphanDrops: orphanDrops, Reparents: reparents, Tombstone: tombs}
}

// planResidual simulates applying a plan in memory (drop tombstones, apply reparents)
// and reports how many duplicate folder paths and orphaned nodes remain, plus the live
// node count. Zero/zero means the plan fully resolves the tree; anything else is work the
// current rule does not cover. Pure, for the dry-run's completeness check.
func planResidual(raw map[string]fetchedNode, plan dedupPlan) (dupPaths, orphans, live int) {
	tomb := make(map[string]bool, len(plan.Tombstone))
	for _, id := range plan.Tombstone {
		tomb[id] = true
	}
	reparent := make(map[string]string, len(plan.Reparents))
	for _, rp := range plan.Reparents {
		reparent[rp.ID] = rp.NewParent
	}
	sim := map[string]drive.Node{}
	for id, fn := range raw {
		if tomb[id] || fn.node.Deleted || (fn.node.Type != drive.TypeFolder && fn.node.Type != drive.TypeFile) {
			continue // tombstoned by the plan, an existing tombstone, or not a real node
		}
		n := fn.node
		if np, ok := reparent[id]; ok {
			n.Parent = np
		}
		sim[id] = n
	}
	live = len(sim)
	tree := drive.BuildTree(sim)
	perPath := map[string]int{}
	for id, n := range sim {
		if n.Type == drive.TypeFolder {
			perPath[tree.Path(id)]++
		}
		if n.Parent != "" && n.Parent != drive.Root {
			if p, ok := sim[n.Parent]; !ok || p.Type != drive.TypeFolder {
				orphans++
			}
		}
	}
	for _, c := range perPath {
		if c > 1 {
			dupPaths++
		}
	}
	return dupPaths, orphans, live
}

// logResultFolders logs every folder that survives the plan, by path, with its direct
// file count, so the operator can confirm their organization is intact before applying.
func logResultFolders(raw map[string]fetchedNode, plan dedupPlan) {
	tomb := make(map[string]bool, len(plan.Tombstone))
	for _, id := range plan.Tombstone {
		tomb[id] = true
	}
	reparent := make(map[string]string, len(plan.Reparents))
	for _, rp := range plan.Reparents {
		reparent[rp.ID] = rp.NewParent
	}
	sim := map[string]drive.Node{}
	for id, fn := range raw {
		if tomb[id] || fn.node.Deleted || (fn.node.Type != drive.TypeFolder && fn.node.Type != drive.TypeFile) {
			continue
		}
		n := fn.node
		if np, ok := reparent[id]; ok {
			n.Parent = np
		}
		sim[id] = n
	}
	tree := drive.BuildTree(sim)
	files := map[string]int{}
	for _, n := range sim {
		if n.Type == drive.TypeFile {
			files[n.Parent]++
		}
	}
	type row struct {
		path  string
		files int
	}
	var rows []row
	for id, n := range sim {
		if n.Type == drive.TypeFolder {
			rows = append(rows, row{tree.Path(id), files[id]})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].path < rows[j].path })
	log.Printf("drive-dedup: RESULT tree = %d folders, %d root-level files", len(rows), files[drive.Root])
	for _, r := range rows {
		log.Printf("drive-dedup: RESULT folder %q (%d files)", r.path, r.files)
	}
}

// DriveDedup is an owner drive dedup-repair. GET dry-runs (logs the full plan + a residual
// check + the resulting folder tree, no writes); GET ?apply=1 executes it (reparent kept
// children, then tombstone redundant folders + duplicate files) and lets it propagate to
// every instance via the shared drive. Self-scoped to the session's own drive.
func (d *Dashboard) DriveDedup(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "repair the drive")
	if !ok {
		return
	}
	dk, ok := d.loadDriveKey(r.Context(), sess)
	if !ok {
		http.Error(w, "no drive", http.StatusNotFound)
		return
	}
	raw := d.cachedDriveNodes(r.Context(), sess, dk)
	plan := planDedup(raw)
	apply := r.URL.Query().Get("apply") == "1"
	mode := "dry-run"
	if apply {
		mode = "APPLY"
	}
	log.Printf("drive-dedup[%s]: %d folder-merges, %d file-dup groups, %d orphan-drops, %d reparents, %d tombstones (from %d nodes)",
		mode, len(plan.Merges), len(plan.FileDups), len(plan.OrphanDrops), len(plan.Reparents), len(plan.Tombstone), len(raw))
	for _, m := range plan.Merges {
		log.Printf("drive-dedup: MERGE folder %q keep=%s drop=%v", m.Path, m.Keep, m.Drop)
	}
	for _, fd := range plan.FileDups {
		log.Printf("drive-dedup: FILE-DUP %q/%q keep=%s drop=%v", fd.Path, fd.Name, fd.Keep, fd.Drop)
	}
	blobDup, emptyFolder := 0, 0
	for _, od := range plan.OrphanDrops {
		if od.Reason == "empty-orphan-folder" {
			emptyFolder++
			log.Printf("drive-dedup: ORPHAN-DROP folder %q id=%s (%s)", od.Name, od.ID, od.Reason)
		} else {
			blobDup++
		}
	}
	log.Printf("drive-dedup: orphan-drops = %d blob-dups + %d empty folders", blobDup, emptyFolder)
	if !apply {
		dupPaths, orphans, live := planResidual(raw, plan)
		log.Printf("drive-dedup: RESIDUAL after plan: %d duplicate folder paths, %d orphaned nodes, of %d live nodes",
			dupPaths, orphans, live)
		logResultFolders(raw, plan)
		fmt.Fprintf(w, "dry-run: %d folder-merges, %d file-dup groups, %d orphan-drops, %d reparents, %d tombstones; residual: %d dup-paths, %d orphans (details in server log)\n",
			len(plan.Merges), len(plan.FileDups), len(plan.OrphanDrops), len(plan.Reparents), len(plan.Tombstone), dupPaths, orphans)
		return
	}
	tree, ok := d.loadDriveTree(r.Context(), sess)
	if !ok {
		http.Error(w, "no drive", http.StatusNotFound)
		return
	}
	for _, rp := range plan.Reparents {
		if n, ok := tree.Get(rp.ID); ok {
			n.Parent = rp.NewParent
			if err := d.putNode(r.Context(), sess, rp.ID, n); err != nil {
				log.Printf("drive-dedup: reparent %s failed: %v", rp.ID, err)
			}
		}
	}
	for _, id := range plan.Tombstone {
		if err := d.putNode(r.Context(), sess, id, drive.Node{Deleted: true}); err != nil {
			log.Printf("drive-dedup: tombstone %s failed: %v", id, err)
		}
	}
	d.invalidateCacheFor(sess.Pubkey)
	log.Printf("drive-dedup[APPLY]: done, %d reparents, %d tombstones", len(plan.Reparents), len(plan.Tombstone))
	fmt.Fprintf(w, "applied: %d reparents, %d tombstones\n", len(plan.Reparents), len(plan.Tombstone))
}
