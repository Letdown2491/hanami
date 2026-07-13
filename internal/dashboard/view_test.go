package dashboard

import (
	"strings"
	"testing"
)

func TestBlossomURI(t *testing.T) {
	sha := "b1674191a88ec5cdd733e4240a81803105dc412d6c6708d53ab94fc248f4f553"
	uri := blossomURI(sha, "sunset.JPG", "pubkeyhex", 184292,
		[]string{"https://blossom.primal.net", "https://cdn.satellite.earth/"}, true, "http://localhost:8787")

	if !strings.HasPrefix(uri, "blossom:"+sha+".jpg") {
		t.Fatalf("bad prefix / extension: %s", uri)
	}
	for _, want := range []string{"as=pubkeyhex", "xs=blossom.primal.net", "xs=cdn.satellite.earth", "sz=184292"} {
		if !strings.Contains(uri, want) {
			t.Errorf("uri missing %q\n%s", want, uri)
		}
	}
	// The loopback ServiceURL host must be filtered out (useless to remote peers).
	if strings.Contains(uri, "localhost") {
		t.Errorf("loopback host leaked into share URI: %s", uri)
	}
	// Hosts must not repeat and must be bare (no scheme / trailing slash).
	if strings.Contains(uri, "https://") || strings.Contains(uri, "http://") {
		t.Errorf("uri leaked a scheme: %s", uri)
	}
}

func TestBlossomURIDefaultsExtToBin(t *testing.T) {
	sha := "b1674191a88ec5cdd733e4240a81803105dc412d6c6708d53ab94fc248f4f553"
	uri := blossomURI(sha, "noext", "", 0, nil, false, "")
	if !strings.HasPrefix(uri, "blossom:"+sha+".bin") {
		t.Errorf("expected .bin default, got %s", uri)
	}
	// No hints → no query string.
	if strings.Contains(uri, "?") {
		t.Errorf("expected no query with no hints, got %s", uri)
	}
}
