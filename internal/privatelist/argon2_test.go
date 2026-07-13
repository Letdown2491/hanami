package privatelist

import "testing"

// A v3 (Argon2id) envelope round-trips through the passphrase path, and the
// reader still recognizes it as a passphrase envelope.
func TestArgon2Envelope(t *testing.T) {
	payload := `{"version":1,"entries":[]}`
	const pass = "correct horse battery staple"

	content, err := EncryptEnvelopeV3(payload, pass)
	if err != nil {
		t.Fatal(err)
	}
	if !IsPassphraseEnvelope(content) {
		t.Fatal("v3 envelope not recognized as passphrase-locked")
	}
	key, err := Unlock(content, pass)
	if err != nil {
		t.Fatalf("unlock with correct passphrase failed: %v", err)
	}
	got, err := DecryptEnvelope(content, key)
	if err != nil || got != payload {
		t.Fatalf("decrypt mismatch: %q err=%v", got, err)
	}
	if _, err := Unlock(content, "wrong"); err == nil {
		t.Error("unlock accepted a wrong passphrase")
	}
}
