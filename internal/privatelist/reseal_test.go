package privatelist

import "testing"

// Re-sealing a v3 (Argon2id) envelope must keep it v3 and stay decryptable with
// the same derived key — regression for the silent v3→v2/iter=0 downgrade.
func TestReencryptPreservesV3(t *testing.T) {
	pass := "correct horse battery staple"
	orig, err := EncryptEnvelopeV3(`{"version":1,"entries":[]}`, pass)
	if err != nil {
		t.Fatal(err)
	}
	env, salt, err := ParseEnvelope(orig)
	if err != nil {
		t.Fatal(err)
	}
	key, err := deriveEnvelopeKey(env, pass, salt)
	if err != nil {
		t.Fatal(err)
	}

	rewritten, err := ReencryptEnvelope(`{"version":1,"entries":[{"sha256":"x"}]}`, orig, key)
	if err != nil {
		t.Fatal(err)
	}
	renv, rsalt, err := ParseEnvelope(rewritten)
	if err != nil {
		t.Fatal(err)
	}
	if renv.V != 3 || renv.KDF != argon2KDF {
		t.Fatalf("rewrite downgraded the KDF: v%d %q", renv.V, renv.KDF)
	}
	// The same passphrase still derives a working key (params + salt preserved).
	rkey, err := deriveEnvelopeKey(renv, pass, rsalt)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := DecryptEnvelope(rewritten, rkey)
	if err != nil {
		t.Fatalf("re-sealed v3 envelope no longer decrypts: %v", err)
	}
	if plain != `{"version":1,"entries":[{"sha256":"x"}]}` {
		t.Errorf("unexpected plaintext: %s", plain)
	}
}

// Out-of-range Argon2 params (a hostile/corrupt envelope) are rejected, not run.
func TestArgon2ParamsBounded(t *testing.T) {
	env := Envelope{V: 3, KDF: argon2KDF, Mem: 4 << 20, Time: 3, Lanes: 4} // 4 GiB
	if _, err := deriveEnvelopeKey(env, "x", make([]byte, 16)); err == nil {
		t.Error("a 4 GiB Argon2 mem parameter should be rejected")
	}
}
