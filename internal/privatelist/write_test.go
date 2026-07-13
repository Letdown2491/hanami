package privatelist

import (
	"testing"
)

func i64(v int64) *int64 { return &v }

func sampleList() PrivateList {
	return PrivateList{Entries: []PrivateEntry{
		{SHA256: "aa11", Name: "secret.pdf", Type: "application/pdf", Size: i64(42), FolderPath: "Vault",
			Encryption: &Encryption{Algorithm: "AES-GCM", Key: "k", IV: "iv"}, Servers: []string{"https://s1"}},
		{SHA256: "bb22", Name: "note.txt", Servers: []string{"https://s2"}},
	}}
}

// Serialize → ParsePayload round-trips a list unchanged.
func TestSerializeRoundTrip(t *testing.T) {
	orig := sampleList()
	payload, err := Serialize(orig)
	if err != nil {
		t.Fatal(err)
	}
	got := ParsePayload(payload)
	if len(got.Entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(got.Entries))
	}
	a := got.Entries[0]
	if a.SHA256 != "aa11" || a.Name != "secret.pdf" || a.FolderPath != "Vault" || a.Encryption == nil || a.Encryption.Key != "k" {
		t.Errorf("entry a not preserved: %+v", a)
	}
	if a.Size == nil || *a.Size != 42 {
		t.Errorf("size not preserved: %+v", a.Size)
	}
}

func TestRemoveEntry(t *testing.T) {
	list, removed := RemoveEntry(sampleList(), "AA11") // case-insensitive
	if removed == nil || removed.SHA256 != "aa11" {
		t.Fatalf("removed = %+v, want aa11", removed)
	}
	if len(removed.Servers) != 1 || removed.Servers[0] != "https://s1" {
		t.Error("removed entry should carry its servers for blob cleanup")
	}
	if len(list.Entries) != 1 || list.Entries[0].SHA256 != "bb22" {
		t.Errorf("remaining = %+v, want just bb22", list.Entries)
	}

	_, none := RemoveEntry(list, "does-not-exist")
	if none != nil {
		t.Error("removing an absent sha should report nil")
	}
}

// A passphrase list survives remove → reencrypt → decrypt with the same key.
func TestReencryptEnvelopeRoundTrip(t *testing.T) {
	salt := []byte("0123456789abcdef")
	iter := 1000
	key, err := DeriveKey("hunter2", salt, iter)
	if err != nil {
		t.Fatal(err)
	}
	payload0, _ := Serialize(sampleList())
	content0, err := EncryptEnvelope(payload0, key, salt, iter)
	if err != nil {
		t.Fatal(err)
	}

	// Decode, remove one, re-encrypt under the same envelope, decode again.
	list := Decode(content0, "pk", nil, key)
	if list.Locked {
		t.Fatal("should decode with passKey")
	}
	reduced, _ := RemoveEntry(list, "aa11")
	payload1, _ := Serialize(reduced)
	content1, err := ReencryptEnvelope(payload1, content0, key)
	if err != nil {
		t.Fatal(err)
	}
	back := Decode(content1, "pk", nil, key)
	if back.Locked || len(back.Entries) != 1 || back.Entries[0].SHA256 != "bb22" {
		t.Fatalf("reencrypted list wrong: locked=%v entries=%+v", back.Locked, back.Entries)
	}
}
