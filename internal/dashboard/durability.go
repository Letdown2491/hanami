package dashboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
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

type durabilityPrefs struct {
	RedundancyTarget int `json:"redundancy_target"`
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
	if json.Unmarshal(b, &p) == nil && p.RedundancyTarget > 0 {
		d.redTarget.Store(int64(p.RedundancyTarget))
	}
}

func (d *Dashboard) persistDurability() {
	b, _ := json.Marshal(durabilityPrefs{RedundancyTarget: d.redundancyTarget()})
	_ = os.WriteFile(d.durabilityPrefsPath(), b, 0o600)
}

// Durability makes blob loss visible: every file is bucketed by how many live
// copies it has (declared servers + the built-in store) against the redundancy
// target, so silent rot on a churned server surfaces as a health signal instead
// of a 404 you discover by clicking. The repair loop (see repair.go) acts on the
// same buckets. This is pure Blossom placement accounting — no events, no
// registry: "how many copies" is re-derived from the cross-server listing hanami
// already fetches each render.

const (
	healthHealthy  = "healthy"  // ≥ target copies
	healthAtRisk   = "atrisk"   // more than one copy, but below target
	healthCritical = "critical" // a single copy — one churn from loss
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
	Target   int
	Healthy  int
	AtRisk   int
	Critical int
	Missing  int
}

// AtRiskTotal is everything below the target (the repairable set).
func (s durabilitySummary) AtRiskTotal() int { return s.AtRisk + s.Critical }

// Total is every file counted, across all health buckets.
func (s durabilitySummary) Total() int { return s.Healthy + s.AtRisk + s.Critical + s.Missing }

// DurablePct is the share of files meeting the target, 0–100.
func (s durabilitySummary) DurablePct() int {
	t := s.Total()
	if t <= 0 {
		return 0
	}
	return s.Healthy * 100 / t
}

// DurablePctLabel is DurablePct as a compact string — never flattening a nonzero
// share down to a bare "0%", which would read as "none safe" when a few are.
func (s durabilitySummary) DurablePctLabel() string {
	t := s.Total()
	if t <= 0 {
		return "100%"
	}
	pct := s.Healthy * 100 / t
	if pct == 0 && s.Healthy > 0 {
		return "<1%"
	}
	return strconv.Itoa(pct) + "%"
}

// AllSafe reports whether every file meets the target.
func (s durabilitySummary) AllSafe() bool { return s.AtRisk+s.Critical+s.Missing == 0 }
