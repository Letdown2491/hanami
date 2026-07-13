package dashboard

import (
	"reflect"
	"testing"
)

func TestApplyListAction(t *testing.T) {
	base := []string{"a", "b", "c"}
	cases := []struct {
		action, target string
		want           []string
	}{
		{"add", "d", []string{"a", "b", "c", "d"}},
		{"add", "b", []string{"a", "b", "c"}}, // dedup
		{"remove", "b", []string{"a", "c"}},
		{"up", "c", []string{"a", "c", "b"}},
		{"up", "a", []string{"a", "b", "c"}}, // first can't go up
		{"down", "a", []string{"b", "a", "c"}},
		{"down", "c", []string{"a", "b", "c"}},   // last can't go down
		{"remove", "z", []string{"a", "b", "c"}}, // absent → no-op
	}
	for _, c := range cases {
		if got := applyListAction(base, c.action, c.target); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %q → %v, want %v", c.action, c.target, got, c.want)
		}
	}
}

func TestNormalizeServerAndRelay(t *testing.T) {
	srv := map[string]string{
		"blossom.example.com":      "https://blossom.example.com",
		"https://cdn.example.com/": "https://cdn.example.com",
		"http://local:8787":        "http://local:8787",
		"wss://relay.example.com":  "", // wrong scheme for a server
		"":                         "",
		"  https://x.com/path/  ":  "https://x.com/path",
	}
	for in, want := range srv {
		if got := normalizeServer(in); got != want {
			t.Errorf("normalizeServer(%q) = %q, want %q", in, got, want)
		}
	}
	rel := map[string]string{
		"relay.example.com":       "wss://relay.example.com",
		"wss://r.example.com/":    "wss://r.example.com",
		"ws://local":              "ws://local",
		"https://cdn.example.com": "", // wrong scheme for a relay
	}
	for in, want := range rel {
		if got := normalizeRelay(in); got != want {
			t.Errorf("normalizeRelay(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestListEvents(t *testing.T) {
	sv := serverListEvent([]string{"https://a", "https://b"})
	if sv.Kind != 10063 || len(sv.Tags) != 2 || sv.Tags[0][0] != "server" || sv.Tags[0][1] != "https://a" {
		t.Errorf("server list event wrong: %+v", sv.Tags)
	}
	rl := relayListEvent([]string{"wss://a"})
	if rl.Kind != 10002 || rl.Tags[0][0] != "r" || rl.Tags[0][1] != "wss://a" {
		t.Errorf("relay list event wrong: %+v", rl.Tags)
	}
}
