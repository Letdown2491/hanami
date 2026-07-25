package discovery

import (
	"reflect"
	"testing"
)

func TestSetBootstrapRelays(t *testing.T) {
	orig := BootstrapRelays
	defer func() { BootstrapRelays = orig }()

	// An empty override keeps the built-in default.
	SetBootstrapRelays(nil)
	if !reflect.DeepEqual(BootstrapRelays, orig) {
		t.Fatalf("empty override should keep the default, got %v", BootstrapRelays)
	}

	// A non-empty override replaces the default and dedupes.
	SetBootstrapRelays([]string{"wss://a", "wss://b", "wss://a"})
	if want := []string{"wss://a", "wss://b"}; !reflect.DeepEqual(BootstrapRelays, want) {
		t.Fatalf("override = %v, want %v", BootstrapRelays, want)
	}
}
