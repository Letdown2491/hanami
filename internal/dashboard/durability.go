package dashboard

import (
	"encoding/json"
	"os"
	"path/filepath"

	"hanami/internal/atomicfile"
)

// redundancyTarget is the current durability target (settings-adjustable at
// runtime, persisted across restarts, overriding the config default).
func (d *Dashboard) redundancyTarget() int {
	if v := int(d.redTarget.Load()); v > 0 {
		return v
	}
	return 3
}

// setRedundancyTarget clamps and persists a new target.
func (d *Dashboard) setRedundancyTarget(n int) {
	if n < 1 {
		n = 1
	}
	if n > 10 {
		n = 10
	}
	d.redTarget.Store(int64(n))
	d.persistDurability()
}

// scrubIntervalMin is the current background-scrub interval in minutes (0 = off),
// settings-adjustable at runtime and persisted across restarts.
func (d *Dashboard) scrubIntervalMin() int { return int(d.scrubMin.Load()) }

// ScrubIntervalMin and RedundancyTarget expose the effective runtime durability
// settings (config seed overridden by any persisted value) for startup logging.
func (d *Dashboard) ScrubIntervalMin() int { return d.scrubIntervalMin() }
func (d *Dashboard) RedundancyTarget() int { return d.redundancyTarget() }

// setScrubInterval clamps and persists a new background-scrub interval (minutes;
// 0 disables), then wakes the running scrub loop so the change takes effect
// without a restart.
func (d *Dashboard) setScrubInterval(n int) {
	if n < 0 {
		n = 0
	}
	if n > 10080 { // cap at a week
		n = 10080
	}
	d.scrubMin.Store(int64(n))
	d.persistDurability()
	select {
	case d.scrubWake <- struct{}{}:
	default: // a wake is already pending; the loop will re-read the current value
	}
}

type durabilityPrefs struct {
	RedundancyTarget int `json:"redundancy_target"`
	// Pointer so an old durability.json without the field falls back to the config
	// value, while an explicit 0 (off) is honored.
	ScrubIntervalMin *int `json:"scrub_interval_min,omitempty"`
}

func (d *Dashboard) durabilityPrefsPath() string {
	return filepath.Join(d.cfg.DataDir, "durability.json")
}

func (d *Dashboard) loadDurabilityPrefs() {
	b, err := os.ReadFile(d.durabilityPrefsPath())
	if err != nil {
		return
	}
	var p durabilityPrefs
	if json.Unmarshal(b, &p) != nil {
		return
	}
	if p.RedundancyTarget > 0 {
		d.redTarget.Store(int64(p.RedundancyTarget))
	}
	if p.ScrubIntervalMin != nil {
		d.scrubMin.Store(int64(*p.ScrubIntervalMin))
	}
}

func (d *Dashboard) persistDurability() {
	iv := d.scrubIntervalMin()
	b, _ := json.Marshal(durabilityPrefs{RedundancyTarget: d.redundancyTarget(), ScrubIntervalMin: &iv})
	// Atomic + concurrency-safe: a crash mid-write must not truncate the file (which
	// would silently revert the runtime overrides on next load), and two concurrent
	// settings POSTs must not interleave a shared temp (see atomicfile).
	_ = atomicfile.WriteFile(d.durabilityPrefsPath(), b)
}

// Durability makes blob loss visible: every file is bucketed by how many live
// copies it has (declared servers + the built-in store) against the redundancy
// target, so silent rot on a churned server surfaces as a health signal instead
// of a 404 you discover by clicking. The repair loop (see repair.go) acts on the
// same buckets. This is pure Blossom placement accounting, no events, no
// registry: "how many copies" is re-derived from the cross-server listing hanami
// already fetches each render.

const (
	healthHealthy  = "healthy"  // ≥ target copies
	healthAtRisk   = "atrisk"   // more than one copy, but below target
	healthCritical = "critical" // a single copy, one churn from loss
	healthMissing  = "missing"  // no live copy found (recoverable only if local)
)

// healthState buckets a file by live copy count against the target.
func healthState(copies, target int) string {
	switch {
	case copies <= 0:
		return healthMissing
	case copies >= target:
		return healthHealthy
	case copies == 1:
		return healthCritical
	default:
		return healthAtRisk
	}
}

// durabilitySummary tallies the current view's files by health, for the header.
type durabilitySummary struct {
	Target    int
	Locations int // achievable distinct locations (built-in + remote servers + synced peers); SingleLocation tests this, NOT the clamped Target
	Healthy   int
	AtRisk    int
	Critical  int
	Missing   int
}

// AtRiskTotal is everything below the target (the repairable set).
func (s durabilitySummary) AtRiskTotal() int { return s.AtRisk + s.Critical }

// Total is every file counted, across all health buckets.
func (s durabilitySummary) Total() int { return s.Healthy + s.AtRisk + s.Critical + s.Missing }

// AllSafe reports whether every file meets the target.
func (s durabilitySummary) AllSafe() bool { return s.AtRisk+s.Critical+s.Missing == 0 }

// SingleLocation reports that the built-in store is the only place files can live: no
// remote Blossom servers and no synced backup peers. Every file then trivially "meets" the
// target, but one copy is not redundancy (a single disk failure loses everything), so the
// UI must not paint this as safely synced. Keyed on the achievable Locations, NOT the
// clamped Target: a user with servers who deliberately sets target=1 has real redundancy
// and must not be told they have only one copy.
func (s durabilitySummary) SingleLocation() bool { return s.Locations <= 1 }
