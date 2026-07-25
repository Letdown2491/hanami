package dashboard

import (
	"encoding/json"
	"os"
	"path/filepath"

	"hanami/internal/atomicfile"
)

// Instance-level sharing policy that the owner adjusts at runtime and that must
// survive a restart: whether public files are world-readable by hash
// (AllowPublicReadsNow, read on the GET /<sha> hot path) and whether share links
// may be created at all. Persisted next to durability.json, same atomic-write
// pattern, so a crash mid-write can't silently revert the policy.

type instancePrefs struct {
	// Pointers so an old file (or a missing field) leaves the config/default in
	// place, while an explicit false is honored.
	AllowPublicReads *bool `json:"allow_public_reads,omitempty"`
	SharingEnabled   *bool `json:"sharing_enabled,omitempty"`
}

func (d *Dashboard) instancePrefsPath() string {
	return filepath.Join(d.cfg.DataDir, "instance.json")
}

func (d *Dashboard) loadInstancePrefs() {
	b, err := os.ReadFile(d.instancePrefsPath())
	if err != nil {
		return
	}
	var p instancePrefs
	if json.Unmarshal(b, &p) != nil {
		return
	}
	if p.AllowPublicReads != nil {
		d.cfg.SetAllowPublicReads(*p.AllowPublicReads)
	}
	if p.SharingEnabled != nil {
		d.shareOn.Store(*p.SharingEnabled)
	}
}

func (d *Dashboard) persistInstance() {
	var prefs instancePrefs
	// Persist public-reads only once it's been explicitly overridden, so toggling
	// the (unrelated) sharing switch can't freeze the config.toml default into a
	// sticky override that later shadows an operator's config edit.
	if v, ok := d.cfg.PublicReadOverride(); ok {
		prefs.AllowPublicReads = &v
	}
	sh := d.shareOn.Load()
	prefs.SharingEnabled = &sh
	b, _ := json.Marshal(prefs)
	// Atomic + concurrency-safe (unique temp per write; see atomicfile): two concurrent
	// settings toggles must not interleave a shared temp file.
	_ = atomicfile.WriteFile(d.instancePrefsPath(), b)
}

// sharingOn reports whether share links may be created and served.
func (d *Dashboard) sharingOn() bool { return d.shareOn.Load() }

// setPublicReads flips the runtime public-read policy and persists it.
func (d *Dashboard) setPublicReads(v bool) {
	d.cfg.SetAllowPublicReads(v)
	d.persistInstance()
}

// setSharingEnabled flips the share-links master switch and persists it.
func (d *Dashboard) setSharingEnabled(v bool) {
	d.shareOn.Store(v)
	d.persistInstance()
}
