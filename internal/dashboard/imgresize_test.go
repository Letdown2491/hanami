package dashboard

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"math/rand"
	"testing"
)

// noiseImg builds a genuinely incompressible image (seeded random RGB, opaque)
// so that downscaling it clearly reduces the encoded byte size. A smooth or
// arithmetic pattern can compress so well that the smaller version is larger,
// tripping the don't-inflate guard — real photos behave like noise, not patterns.
func noiseImg(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = byte(rng.Intn(256)), byte(rng.Intn(256)), byte(rng.Intn(256)), 255
	}
	return img
}

func makeJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, noiseImg(w, h), &jpeg.Options{Quality: 92}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, noiseImg(w, h)); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestResizeForUpload(t *testing.T) {
	// A JPEG wider than the cap is downscaled to fit + re-encoded, smaller.
	big := makeJPEG(t, 4000, 3000)
	out, ok := resizeForUpload(big, 2560)
	if !ok {
		t.Fatal("a 4000px JPEG should be resized at cap 2560")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if format != "jpeg" {
		t.Errorf("format = %q, want jpeg", format)
	}
	if cfg.Width != 2560 || cfg.Height > 2560 {
		t.Errorf("resized dims = %dx%d, want long edge 2560", cfg.Width, cfg.Height)
	}
	if len(out) >= len(big) {
		t.Errorf("resized bytes not smaller: %d >= %d", len(out), len(big))
	}

	// A JPEG already within the cap passes through byte-for-byte.
	small := makeJPEG(t, 800, 600)
	if got, ok := resizeForUpload(small, 2560); ok || !bytes.Equal(got, small) {
		t.Error("an 800px JPEG should pass through unchanged at cap 2560")
	}

	// max <= 0 disables it.
	if got, ok := resizeForUpload(big, 0); ok || !bytes.Equal(got, big) {
		t.Error("cap 0 should disable resizing")
	}

	// A large PNG resizes and stays PNG (keeps alpha capability).
	bigPNG := makePNG(t, 4000, 2000)
	outPNG, ok := resizeForUpload(bigPNG, 2048)
	if !ok {
		t.Fatal("a 4000px PNG should be resized at cap 2048")
	}
	if _, format, _ := image.DecodeConfig(bytes.NewReader(outPNG)); format != "png" {
		t.Errorf("PNG resized to format %q, want png", format)
	}

	// Non-image bytes pass through untouched.
	if got, ok := resizeForUpload([]byte("not an image"), 2560); ok || string(got) != "not an image" {
		t.Error("non-image should pass through")
	}
}
