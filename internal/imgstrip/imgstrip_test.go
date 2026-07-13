package imgstrip

import (
	"bytes"
	"testing"
)

// seg builds a JPEG marker segment: FF <marker> <len-hi> <len-lo> <payload>.
func seg(marker byte, payload []byte) []byte {
	n := len(payload) + 2
	return append([]byte{0xFF, marker, byte(n >> 8), byte(n)}, payload...)
}

func TestStripJPEGRemovesMetadataKeepsPixels(t *testing.T) {
	exif := seg(0xE1, append([]byte("Exif\x00\x00"), []byte("GPS 12.34, -56.78 secret")...))
	xmp := seg(0xE1, []byte("http://ns.adobe.com/xap/1.0/\x00<xmp/>"))
	com := seg(0xFE, []byte("made with SecretCam"))
	jfif := seg(0xE0, []byte("JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00"))
	icc := seg(0xE2, []byte("ICC_PROFILE\x00 color data"))
	dqt := seg(0xDB, []byte{0x00, 1, 2, 3, 4})
	scan := []byte{0xFF, 0xDA, 0x00, 0x08, 1, 2, 3, 4, 5, 6, /* entropy */ 0x11, 0x22, 0xFF, 0x00, 0x33, 0xFF, 0xD9}

	var in bytes.Buffer
	in.Write([]byte{0xFF, 0xD8}) // SOI
	in.Write(jfif)
	in.Write(exif)
	in.Write(xmp)
	in.Write(icc)
	in.Write(com)
	in.Write(dqt)
	in.Write(scan)

	out := StripJPEG(in.Bytes())

	if bytes.Contains(out, []byte("secret")) || bytes.Contains(out, []byte("SecretCam")) || bytes.Contains(out, []byte("xmp")) {
		t.Error("metadata survived the strip")
	}
	if !bytes.Contains(out, []byte("JFIF")) {
		t.Error("JFIF (APP0) should be kept")
	}
	if !bytes.Contains(out, []byte("ICC_PROFILE")) {
		t.Error("ICC profile (APP2) should be kept for colour")
	}
	// The compressed scan data (incl. the SOS marker + entropy) must be intact.
	if !bytes.Contains(out, scan) {
		t.Error("scan data must be copied verbatim")
	}
	if out[0] != 0xFF || out[1] != 0xD8 {
		t.Error("output must still start with SOI")
	}
}

func TestStripJPEGPassThroughNonJPEG(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', 1, 2, 3}
	if got := StripJPEG(png); !bytes.Equal(got, png) {
		t.Error("non-JPEG should be returned unchanged")
	}
	if IsJPEG(png) {
		t.Error("PNG should not be detected as JPEG")
	}
}

func TestStripJPEGMalformedReturnsOriginal(t *testing.T) {
	// SOI then a segment claiming an absurd length → return original untouched.
	bad := []byte{0xFF, 0xD8, 0xFF, 0xE1, 0x7F, 0xFF, 'x'}
	if got := StripJPEG(bad); !bytes.Equal(got, bad) {
		t.Error("malformed JPEG should be returned unchanged, not corrupted")
	}
}
