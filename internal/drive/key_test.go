package drive

import "testing"

func TestNewKeyRandomAndSized(t *testing.T) {
	a, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != KeyLen {
		t.Fatalf("key len = %d, want %d", len(a), KeyLen)
	}
	b, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Error("two generated keys are identical (not random)")
	}
}

func TestWrapDecodeRoundTrip(t *testing.T) {
	k, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	got, err := Wrap(k).Decode()
	if err != nil {
		t.Fatal(err)
	}
	if got != k {
		t.Error("Wrap -> Decode did not round-trip")
	}
}

func TestDecodeRejectsBadInput(t *testing.T) {
	if _, err := (KeyDoc{K: "nothex!!"}).Decode(); err == nil {
		t.Error("non-hex key should error")
	}
	if _, err := (KeyDoc{K: "abcd"}).Decode(); err == nil {
		t.Error("short key should error")
	}
}
