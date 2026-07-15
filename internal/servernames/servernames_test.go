package servernames

import (
	"strings"
	"testing"
)

func TestParseAndEventRoundTrip(t *testing.T) {
	names := map[string]string{
		"https://blossom.primal.net":   "Primal",
		"https://blossom.nostr.build/": "nostr.build", // trailing slash normalizes
	}
	ev := Event(names)
	if ev.Kind != Kind {
		t.Fatalf("kind = %d, want %d", ev.Kind, Kind)
	}
	if d := ev.Tags.GetD(); d != Identifier {
		t.Errorf("d-tag = %q, want %q", d, Identifier)
	}
	got := Parse(&ev)
	if got["https://blossom.primal.net"] != "Primal" {
		t.Errorf("primal name = %q", got["https://blossom.primal.net"])
	}
	if got["https://blossom.nostr.build"] != "nostr.build" {
		t.Errorf("nostr.build name (trailing slash) = %q", got["https://blossom.nostr.build"])
	}
}

func TestParseNil(t *testing.T) {
	if len(Parse(nil)) != 0 {
		t.Error("Parse(nil) should be empty")
	}
}

func TestSet(t *testing.T) {
	m := map[string]string{"https://a": "A"}
	m2 := Set(m, "https://b/", "B")
	if m2["https://b"] != "B" {
		t.Errorf("set B = %q", m2["https://b"])
	}
	if len(m) != 1 {
		t.Error("Set should not mutate the input map")
	}
	// An empty name clears the entry.
	m2 = Set(m2, "https://a", "   ")
	if _, ok := m2["https://a"]; ok {
		t.Error("empty name should remove the entry")
	}
}

func TestEventDropsEmptyAndClips(t *testing.T) {
	long := strings.Repeat("x", 100)
	ev := Event(map[string]string{"https://a": "", "https://b": "B", "https://c": long})
	got := Parse(&ev)
	if _, ok := got["https://a"]; ok {
		t.Error("empty name should not be in the event")
	}
	if got["https://b"] != "B" {
		t.Error("b should be present")
	}
	if len(got["https://c"]) > maxName {
		t.Errorf("name not clipped: len %d", len(got["https://c"]))
	}
}
