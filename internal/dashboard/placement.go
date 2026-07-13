package dashboard

import "sync"

// verifiedPlacement overlays HEAD-verified truth onto the /list-derived library
// view. BUD-12 marks /list optional and unreliable, so a server can hold a blob
// without listing it (under-report) or keep listing one it dropped (over-report).
// Every HEAD hanami already performs — during a copy, a durability scrub, or
// repair-on-read — records the ground truth here, and the library view corrects
// its copy counts with it. In-memory and best-effort: it only ever makes counts
// MORE accurate than /list alone, and refreshes whenever a blob is touched again.
type verifiedPlacement struct {
	mu   sync.Mutex
	seen map[string]map[string]bool // sha -> server(trimmed) -> present
}

func newVerifiedPlacement() *verifiedPlacement {
	return &verifiedPlacement{seen: map[string]map[string]bool{}}
}

// record notes a single HEAD result for (sha, server).
func (v *verifiedPlacement) record(sha, server string, present bool) {
	server = trimSlash(server)
	v.mu.Lock()
	defer v.mu.Unlock()
	m := v.seen[sha]
	if m == nil {
		m = map[string]bool{}
		v.seen[sha] = m
	}
	m[server] = present
}

// recordProbe records a full placement probe: every reachable server that
// answered, marked present iff it's in have.
func (v *verifiedPlacement) recordProbe(sha string, have, reachable []string) {
	hs := make(map[string]bool, len(have))
	for _, s := range have {
		hs[trimSlash(s)] = true
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	m := v.seen[sha]
	if m == nil {
		m = map[string]bool{}
		v.seen[sha] = m
	}
	for _, srv := range reachable {
		k := trimSlash(srv)
		m[k] = hs[k]
	}
}

// correctedServers adjusts a blob's /list server set with verified truth:
// verified-absent servers are dropped, verified-present ones appended. The /list
// order is preserved (the primary is still used for the direct URL and healing);
// verified-only servers come after. Returns listServers unchanged when nothing is
// known, so the common path allocates minimally.
func (v *verifiedPlacement) correctedServers(sha string, listServers []string) []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	known := v.seen[sha]
	if len(known) == 0 {
		return listServers
	}
	out := make([]string, 0, len(listServers)+len(known))
	inOut := make(map[string]bool, len(listServers)+len(known))
	for _, s := range listServers {
		k := trimSlash(s)
		if present, ok := known[k]; ok && !present {
			continue // HEAD says it's gone
		}
		if !inOut[k] {
			out = append(out, s)
			inOut[k] = true
		}
	}
	for srv, present := range known {
		if present && !inOut[srv] {
			out = append(out, srv)
			inOut[srv] = true
		}
	}
	return out
}
