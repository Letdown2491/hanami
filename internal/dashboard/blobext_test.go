package dashboard

import "testing"

func TestBlobExt(t *testing.T) {
	for _, tc := range []struct {
		mime, name, want string
	}{
		{"image/png", "photo.png", ".png"},           // name extension wins
		{"image/jpeg", "IMG_1234", ".jpg"},           // no name ext → canonical from MIME
		{"image/jpeg", "", ".jpg"},                   // no name at all → MIME
		{"video/mp4", "clip", ".mp4"},                // video
		{"application/pdf", "doc", ".pdf"},           // pdf
		{"image/jpeg; charset=binary", "x", ".jpg"},  // MIME with params
		{"application/octet-stream", "", ""},         // unknown/generic → bare hash
		{"", "", ""},                                 // nothing → bare hash
		{"", "archive.zip", ".zip"},                  // unknown MIME but a real name ext
		{"image/png", "noext", ".png"},               // hash-like/no-ext name → MIME
	} {
		got := blobExt(tc.mime, tc.name)
		if got != tc.want {
			t.Errorf("blobExt(%q, %q) = %q, want %q", tc.mime, tc.name, got, tc.want)
		}
	}
}
