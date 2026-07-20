package appdata

import (
	"encoding/base64"
	"strings"
	"testing"
)

// fakeEnc/fakeDec are a trivial reversible stand-in for NIP-44-to-self, so the
// tests exercise Event/Parse round-tripping without a signer. The "b64:" prefix
// makes it obvious in assertions that content was transformed, not stored raw.
func fakeEnc(s string) (string, error) {
	return "b64:" + base64.StdEncoding.EncodeToString([]byte(s)), nil
}

func fakeDec(s string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, "b64:"))
	return string(raw), err
}

type prefsFixture struct {
	View string `json:"view"`
	N    int    `json:"n"`
}

func TestEventParseRoundTrip(t *testing.T) {
	in := prefsFixture{View: "list", N: 7}
	ev, err := Event(NSPrefs, fakeEnc, in)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Kind != Kind {
		t.Errorf("kind = %d, want %d", ev.Kind, Kind)
	}
	if d := ev.Tags.GetD(); d != NSPrefs {
		t.Errorf("d tag = %q, want %q", d, NSPrefs)
	}
	if strings.Contains(ev.Content, "list") || strings.Contains(ev.Content, "view") {
		t.Errorf("content should be encrypted, not plaintext: %q", ev.Content)
	}

	var out prefsFixture
	if err := Parse(&ev, fakeDec, &out); err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Errorf("round-trip = %+v, want %+v", out, in)
	}
}

// A nil event means "no such app-data entry": Parse leaves out at its default and
// does not error, so callers get their seeded defaults.
func TestParseNilEventKeepsDefaults(t *testing.T) {
	out := prefsFixture{View: "icons", N: 1} // caller-seeded defaults
	if err := Parse(nil, fakeDec, &out); err != nil {
		t.Fatalf("nil event should not error: %v", err)
	}
	if (out != prefsFixture{View: "icons", N: 1}) {
		t.Errorf("nil event mutated out: %+v", out)
	}
}

// A read-only session (no signer) has no crypto: Event and Parse both error
// rather than silently writing/reading plaintext.
func TestNoCryptoErrors(t *testing.T) {
	if _, err := Event(NSPins, nil, prefsFixture{}); err == nil {
		t.Error("Event with nil enc should error")
	}
	ev, _ := Event(NSPins, fakeEnc, prefsFixture{View: "x"})
	var out prefsFixture
	if err := Parse(&ev, nil, &out); err == nil {
		t.Error("Parse with nil dec should error")
	}
}

// A decrypt failure (wrong key / corrupt content) surfaces as an error, and the
// caller keeps whatever defaults out held.
func TestParseDecryptError(t *testing.T) {
	ev, _ := Event(NSPins, fakeEnc, prefsFixture{View: "x"})
	badDec := func(string) (string, error) { return "", errString("boom") }
	var out prefsFixture
	if err := Parse(&ev, badDec, &out); err == nil {
		t.Error("Parse should propagate a decrypt error")
	}
}

type errString string

func (e errString) Error() string { return string(e) }
