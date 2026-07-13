// Package imgstrip removes privacy-sensitive metadata from images before upload
// without recompressing them — so GPS coordinates, camera model, timestamps,
// and XMP are gone but the pixels (and thus quality) are untouched.
package imgstrip

// IsJPEG reports whether b starts with the JPEG SOI marker.
func IsJPEG(b []byte) bool {
	return len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF
}

// StripJPEG returns a copy of a JPEG with its metadata segments removed: APP1
// (EXIF + XMP), APP3–APP15, and COM comments. It keeps APP0 (JFIF) and APP2
// (ICC colour profile) so display and colour are unaffected, and copies the
// compressed scan data verbatim. If b isn't a parseable JPEG it's returned
// unchanged (never corrupt output).
func StripJPEG(b []byte) []byte {
	if !IsJPEG(b) {
		return b
	}
	out := make([]byte, 0, len(b))
	out = append(out, 0xFF, 0xD8) // SOI
	i := 2
	for i+1 < len(b) {
		if b[i] != 0xFF {
			return b // malformed — don't risk corrupting
		}
		marker := b[i+1]
		switch {
		case marker == 0xD9: // EOI — copy the rest
			return append(out, b[i:]...)
		case marker == 0xDA: // SOS — header done; scan data follows to the end
			return append(out, b[i:]...)
		case marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7):
			out = append(out, b[i], b[i+1]) // standalone marker, no payload
			i += 2
			continue
		}
		if i+4 > len(b) {
			return b
		}
		segLen := int(b[i+2])<<8 | int(b[i+3]) // includes the 2 length bytes
		end := i + 2 + segLen
		if segLen < 2 || end > len(b) {
			return b
		}
		drop := marker == 0xE1 || (marker >= 0xE3 && marker <= 0xEF) || marker == 0xFE
		if !drop {
			out = append(out, b[i:end]...)
		}
		i = end
	}
	return out
}
