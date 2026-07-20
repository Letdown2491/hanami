package dashboard

import "testing"

func TestValidFolderColor(t *testing.T) {
	for _, c := range []string{"", "red", "blue", "gray"} {
		if !validFolderColor(c) {
			t.Errorf("%q should be valid", c)
		}
	}
	for _, c := range []string{"pink", "#ff0000", "RED", "magenta"} {
		if validFolderColor(c) {
			t.Errorf("%q should be rejected", c)
		}
	}
}

func TestClampEmoji(t *testing.T) {
	keep := []string{"🎵", "📁", "❤️", "🚀"}
	for _, e := range keep {
		if got := clampEmoji(e); got != e {
			t.Errorf("clampEmoji(%q) = %q, want kept", e, got)
		}
	}
	// Plain text, whitespace, over-long, and ASCII are rejected (cleared to "").
	drop := []string{"A", "1", "hi", "a🎵", "🎵 🎵", "🎵🎵🎵🎵🎵🎵🎵🎵🎵", "<b>", " "}
	for _, e := range drop {
		if got := clampEmoji(e); got != "" {
			t.Errorf("clampEmoji(%q) = %q, want cleared", e, got)
		}
	}
	if got := clampEmoji("  🎬  "); got != "🎬" {
		t.Errorf("clampEmoji should trim surrounding space, got %q", got)
	}
}
