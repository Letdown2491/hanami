package dashboard

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"hanami/internal/session"
)

// The Storage pane renders the background-check control (owner) and the Advanced
// pane the About row, so the new settings surface actually reaches the page.
func TestSettingsScrubAndAboutRender(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)

	render := func(data settingsData) string {
		var b bytes.Buffer
		if err := d.settings.Execute(&b, data); err != nil {
			t.Fatalf("settings template: %v", err)
		}
		return b.String()
	}

	// Storage pane, owner + writer: the interval select and its options show.
	storage := render(settingsData{
		Pane: "storage", CanWrite: true, IsAdmin: true,
		ScrubInterval: 180, ScrubOptions: scrubOptions(), ScrubLabel: scrubLabel(180),
		TargetOptions: []int{1, 2, 3}, Target: 3,
	})
	for _, want := range []string{"Background check", "/settings/scrub-interval", "Every 3 hours", `value="180" selected`} {
		if !strings.Contains(storage, want) {
			t.Errorf("storage pane missing %q", want)
		}
	}

	// A non-admin writer sees the read-only label, not the select.
	ro := render(settingsData{Pane: "storage", CanWrite: true, IsAdmin: false, ScrubInterval: 60, ScrubOptions: scrubOptions(), ScrubLabel: scrubLabel(60)})
	if strings.Contains(ro, "/settings/scrub-interval") {
		t.Error("non-admin should not get the scrub-interval form")
	}
	if !strings.Contains(ro, "Every hour") {
		t.Error("non-admin should see the read-only interval label")
	}

	// About pane: the Version card shows the running version.
	adv := render(settingsData{Pane: "about", Version: "9.9.9", Build: "abc1234", Mode: "bunker (full signing)"})
	for _, want := range []string{"About", "9.9.9", "abc1234"} {
		if !strings.Contains(adv, want) {
			t.Errorf("about pane missing %q", want)
		}
	}
}
