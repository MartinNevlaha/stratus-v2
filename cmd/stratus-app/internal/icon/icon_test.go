package icon

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

var (
	orange = color.NRGBA{R: 0xf0, G: 0x88, B: 0x3e, A: 0xff}
	ring   = color.NRGBA{R: 0x0d, G: 0x11, B: 0x17, A: 0xff}
)

func decode(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode PNG: %v", err)
	}
	return img
}

func at(img image.Image, x, y int) color.NRGBA {
	return color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
}

// distSq is the squared distance of (x, y) from the attention dot's center.
func distSq(x, y int) int {
	dx, dy := x-218, y-38
	return dx*dx + dy*dy
}

func TestAppIcon_Is256Square(t *testing.T) {
	img := decode(t, AppIcon())
	if b := img.Bounds(); b.Dx() != 256 || b.Dy() != 256 {
		t.Fatalf("size = %dx%d, want 256x256", b.Dx(), b.Dy())
	}
	if a := at(img, 0, 0).A; a != 0 {
		t.Errorf("pixel (0,0) alpha = %d, want 0", a)
	}
}

// The icon is the cloud glyph alone: its middle is the cloud's colour, not
// the white background of the logo.
func TestAppIcon_CenterIsOpaqueAndNotWhite(t *testing.T) {
	c := at(decode(t, AppIcon()), 128, 128)
	if c.A != 0xff {
		t.Errorf("pixel (128,128) alpha = %d, want 255", c.A)
	}
	if c.R >= 0xe0 && c.G >= 0xe0 && c.B >= 0xe0 {
		t.Errorf("pixel (128,128) = %v, want the cloud's colour, not near-white", c)
	}
}

func TestTrayIcon_AttentionAddsDot(t *testing.T) {
	if got := at(decode(t, TrayIcon(true)), 218, 38); got != orange {
		t.Errorf("with attention pixel (218,38) = %v, want %v", got, orange)
	}
	if got := at(decode(t, TrayIcon(false)), 218, 38); got == orange {
		t.Errorf("without attention pixel (218,38) = %v, want no dot", got)
	}
}

func TestTrayIcon_WithoutAttentionIsAppIcon(t *testing.T) {
	if !bytes.Equal(TrayIcon(false), AppIcon()) {
		t.Error("TrayIcon(false) differs from AppIcon()")
	}
}

func TestTrayIcon_RingSeparatesDotFromLogo(t *testing.T) {
	img := decode(t, TrayIcon(true))
	plain := decode(t, AppIcon())
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			got := at(img, x, y)
			var want color.NRGBA
			switch d := distSq(x, y); {
			case d <= 36*36:
				want = orange
			case d <= 42*42:
				want = ring
			default:
				want = at(plain, x, y)
			}
			if got != want {
				t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, got, want)
			}
		}
	}
}
