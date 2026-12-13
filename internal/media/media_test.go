package media

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func TestProcessStripsMetadataAndResizes(t *testing.T) {
	src := jpegBytes(t, 80, 40)
	payload := []byte("Exif\x00\x00GPSLatitudeGPSLongitude")
	segLen := len(payload) + 2
	app1 := []byte{0xFF, 0xE1, byte(segLen >> 8), byte(segLen)}
	app1 = append(app1, payload...)
	tagged := append([]byte{}, src[:2]...)
	tagged = append(tagged, app1...)
	tagged = append(tagged, src[2:]...)
	if !bytes.Contains(tagged, []byte("GPSLatitude")) {
		t.Fatal("fixture lost the gps marker")
	}

	out, err := Process(tagged)
	if err != nil {
		t.Fatal(err)
	}
	if out.Format != "jpeg" {
		t.Fatalf("format %s", out.Format)
	}
	if out.Width != 80 || out.Height != 40 {
		t.Fatalf("size %dx%d", out.Width, out.Height)
	}
	if err := CheckOutputClean(out.Display); err != nil {
		t.Fatal(err)
	}
	if err := CheckOutputClean(out.Thumb); err != nil {
		t.Fatal(err)
	}
}

func TestProcessKeepsTransparencyAsPNG(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 12, 8))
	img.SetNRGBA(1, 1, color.NRGBA{R: 200, G: 40, B: 40, A: 10})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	out, err := Process(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if out.Format != "png" {
		t.Fatalf("format %s", out.Format)
	}
	if _, err := png.Decode(bytes.NewReader(out.Display)); err != nil {
		t.Fatal(err)
	}
}

func TestProcessRejectsJunk(t *testing.T) {
	if _, err := Process([]byte("not an image")); err == nil {
		t.Fatal("expected an error")
	}
}

func TestNormalizeIconRejectsScript(t *testing.T) {
	bad := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	if _, _, err := NormalizeIcon(bad); err == nil {
		t.Fatal("expected script svg to be rejected")
	}
	ok := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10"/></svg>`)
	out, ext, err := NormalizeIcon(ok)
	if err != nil || ext != "svg" || !bytes.Equal(out, ok) {
		t.Fatalf("svg icon: %q %v %v", ext, err, out)
	}
}

func jpegBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 3), G: uint8(y * 5), B: 90, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
