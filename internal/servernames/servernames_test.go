package servernames

import (
	"strings"
	"testing"
)

func TestSet(t *testing.T) {
	m := map[string]string{"https://a": "A"}
	m2 := Set(m, "https://b/", "B") // trailing slash normalizes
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

func TestSetClipsLongName(t *testing.T) {
	long := strings.Repeat("x", 100)
	m := Set(map[string]string{}, "https://c", long)
	if len(m["https://c"]) > maxName {
		t.Errorf("name not clipped: len %d", len(m["https://c"]))
	}
}
