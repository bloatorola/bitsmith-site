// Package media turns an uploaded photo into a display image and a thumbnail.
// Both are re-encoded, which drops EXIF, including GPS. Camera date and
// orientation are read first and applied; the location is never stored.
package media

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"strings"

	_ "image/gif"

	"github.com/disintegration/imaging"
	"github.com/rwcarlsen/goexif/exif"
	_ "golang.org/x/image/webp"
)

const (
	maxPixels   = 40_000_000
	displayEdge = 2400
	thumbEdge   = 960
)

var (
	ErrUnsupported = errors.New("unsupported image")
	ErrTooBig      = errors.New("image dimensions are too large")
)

// Processed is the stripped, oriented photo ready to store.
type Processed struct {
	Display []byte
	Thumb   []byte
	Format  string // "jpeg" or "png"
	Width   int
	Height  int
	ThumbW  int
	ThumbH  int
	TakenAt string // camera clock, "2006-01-02T15:04:05", or empty. No location.
}

// Process decodes JPEG, PNG, GIF (first frame), or WebP.
func Process(data []byte) (Processed, error) {
	var out Processed
	if len(data) < 12 || sniff(data) == "" {
		return out, ErrUnsupported
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return out, ErrUnsupported
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxPixels {
		return out, ErrTooBig
	}

	orient, taken := readMeta(data)
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return out, ErrUnsupported
	}
	img = applyOrientation(img, orient)
	if !opaque(img) {
		out.Format = "png"
	} else {
		out.Format = "jpeg"
	}

	display := imaging.Fit(img, displayEdge, displayEdge, imaging.Lanczos)
	thumb := imaging.Fit(img, thumbEdge, thumbEdge, imaging.Lanczos)

	out.Display, err = encode(display, out.Format, 85)
	if err != nil {
		return Processed{}, err
	}
	out.Thumb, err = encode(thumb, out.Format, 76)
	if err != nil {
		return Processed{}, err
	}
	out.Width = display.Bounds().Dx()
	out.Height = display.Bounds().Dy()
	out.ThumbW = thumb.Bounds().Dx()
	out.ThumbH = thumb.Bounds().Dy()
	out.TakenAt = taken
	return out, nil
}

func encode(img image.Image, format string, quality int) ([]byte, error) {
	var buf bytes.Buffer
	var err error
	if format == "png" {
		err = png.Encode(&buf, img)
	} else {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality})
	}
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func sniff(data []byte) string {
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "jpeg"
	}
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return "png"
	}
	if len(data) >= 6 && (bytes.Equal(data[:6], []byte("GIF87a")) || bytes.Equal(data[:6], []byte("GIF89a"))) {
		return "gif"
	}
	if len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		return "webp"
	}
	return ""
}

// readMeta pulls orientation and the camera date. GPS tags are ignored.
func readMeta(data []byte) (orient int, taken string) {
	orient = 1
	x, err := exif.Decode(bytes.NewReader(data))
	if err != nil {
		return orient, ""
	}
	if tag, err := x.Get(exif.Orientation); err == nil {
		if v, err := tag.Int(0); err == nil && v >= 1 && v <= 8 {
			orient = v
		}
	}
	if tm, err := x.DateTime(); err == nil && !tm.IsZero() {
		taken = tm.Format("2006-01-02T15:04:05")
	}
	return orient, taken
}

func applyOrientation(img image.Image, orientation int) image.Image {
	switch orientation {
	case 2:
		return imaging.FlipH(img)
	case 3:
		return imaging.Rotate180(img)
	case 4:
		return imaging.FlipV(img)
	case 5:
		return imaging.Rotate270(imaging.FlipH(img))
	case 6:
		return imaging.Rotate270(img)
	case 7:
		return imaging.Rotate90(imaging.FlipH(img))
	case 8:
		return imaging.Rotate90(img)
	default:
		return img
	}
}

func opaque(img image.Image) bool {
	b := img.Bounds()
	stepX := b.Dx() / 24
	stepY := b.Dy() / 24
	if stepX < 1 {
		stepX = 1
	}
	if stepY < 1 {
		stepY = 1
	}
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			_, _, _, a := img.At(x, y).RGBA()
			if a < 0xff00 {
				return false
			}
		}
	}
	return true
}

// WriteAtomic replaces path with data, or leaves the old file in place.
func WriteAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := writeFile(tmp, data); err != nil {
		return err
	}
	if err := rename(tmp, path); err != nil {
		_ = remove(tmp)
		return err
	}
	return nil
}

// The file operations are variables so tests can stay in this package
// without an extra abstraction. They point at the os functions in file.go.
var (
	writeFile = defaultWriteFile
	rename    = defaultRename
	remove    = defaultRemove
)

func CheckOutputClean(b []byte) error {
	if bytes.Contains(b, []byte("GPSLatitude")) || bytes.Contains(b, []byte("Exif")) {
		return fmt.Errorf("encoded image still carries metadata")
	}
	if _, err := jpeg.Decode(bytes.NewReader(b)); err != nil {
		if _, err2 := png.Decode(bytes.NewReader(b)); err2 != nil {
			return err
		}
	}
	return nil
}

// NormalizeIcon accepts a small SVG, JPEG, PNG, GIF, or WebP and returns
// bytes safe to serve. SVG is rejected if it contains scripts or remote links.
// Raster icons are re-encoded so they carry no EXIF.
func NormalizeIcon(data []byte) ([]byte, string, error) {
	if len(data) == 0 || len(data) > 200<<10 {
		return nil, "", ErrUnsupported
	}
	head := data
	if len(head) > 256 {
		head = head[:256]
	}
	if bytes.Contains(bytes.ToLower(head), []byte("<svg")) {
		if err := rejectSVG(data); err != nil {
			return nil, "", err
		}
		return data, "svg", nil
	}
	if sniff(data) == "" {
		return nil, "", ErrUnsupported
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", ErrUnsupported
	}
	img = imaging.Fit(img, 256, 256, imaging.Lanczos)
	if !opaque(img) {
		b, err := encode(img, "png", 85)
		return b, "png", err
	}
	b, err := encode(img, "jpeg", 85)
	return b, "jpg", err
}

func rejectSVG(data []byte) error {
	s := strings.ToLower(string(data))
	if !strings.Contains(s, "<svg") {
		return ErrUnsupported
	}
	banned := []string{
		"<script", "foreignobject", "onload", "onerror", "onclick", "onmouseover",
		"javascript:", "<iframe", "<embed", "<object", "xlink:href",
		`href="http`, `href='http`,
	}
	for _, b := range banned {
		if strings.Contains(s, b) {
			return ErrUnsupported
		}
	}
	return nil
}

// Drain is a small helper for limited reads.
func Drain(r io.Reader, max int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, ErrTooBig
	}
	return b, nil
}
