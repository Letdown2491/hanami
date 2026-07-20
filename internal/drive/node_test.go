package drive

import (
	"reflect"
	"strings"
	"testing"
)

func TestNewID(t *testing.T) {
	a, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 16 {
		t.Errorf("id len = %d, want 16", len(a))
	}
	b, _ := NewID()
	if a == b {
		t.Error("two ids identical (not random)")
	}
}

func TestNodeEventRoundTrip(t *testing.T) {
	dk, _ := NewKey()

	file := Node{
		Type: TypeFile, Name: "report.pdf", Parent: "folder123",
		BlobHash: "abc", Size: 2048, MIME: "application/pdf",
		Public: false, BlobKey: "deadbeef", BlobNonce: "cafe", UploadedAt: 1700,
	}
	ev, err := NodeEvent("node1", file, dk)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Kind != NodeKind {
		t.Errorf("kind = %d, want %d", ev.Kind, NodeKind)
	}
	if ev.Tags.GetD() != "node1" {
		t.Errorf("d = %q, want node1", ev.Tags.GetD())
	}
	if strings.Contains(ev.Content, "report.pdf") || strings.Contains(ev.Content, "deadbeef") {
		t.Error("content must be encrypted, name/key leaked in plaintext")
	}

	id, got, err := ParseNode(&ev, dk)
	if err != nil {
		t.Fatal(err)
	}
	if id != "node1" || !reflect.DeepEqual(got, file) {
		t.Errorf("round-trip: id=%q node=%+v", id, got)
	}
}

func TestParseNodeWrongKeyFails(t *testing.T) {
	dk, _ := NewKey()
	other, _ := NewKey()
	ev, _ := NodeEvent("n", Node{Type: TypeFolder, Name: "Secret", Parent: Root}, dk)
	if _, _, err := ParseNode(&ev, other); err == nil {
		t.Error("decrypting with the wrong drive key should fail")
	}
}
