// Package icon draws the app's icons from the Stratus logo: the window and
// menu icon, and the tray icon with a dot that asks for attention.
package icon

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/draw"
	"image/png"
)

const size = 256

//go:embed logo.png
var logoPNG []byte

var (
	dotColor  = color.NRGBA{R: 0xf0, G: 0x88, B: 0x3e, A: 0xff}
	ringColor = color.NRGBA{R: 0x0d, G: 0x11, B: 0x17, A: 0xff} // the page background
)

// The attention dot: a disc centered at (dotX, dotY) inside a ring that keeps
// it apart from the logo.
const (
	dotX, dotY  = 218, 38
	dotRadius   = 36
	ringOutside = dotRadius + 6
)

// AppIcon returns the logo centered on a transparent 256×256 PNG.
func AppIcon() []byte {
	return encode(canvas())
}

// TrayIcon returns AppIcon; with attention it adds a #f0883e disc of radius 36
// centered at (218, 38) inside a 6 px #0d1117 ring.
func TrayIcon(attention bool) []byte {
	img := canvas()
	if attention {
		for y := dotY - ringOutside; y <= dotY+ringOutside; y++ {
			for x := dotX - ringOutside; x <= dotX+ringOutside; x++ {
				dx, dy := x-dotX, y-dotY
				switch d := dx*dx + dy*dy; {
				case d <= dotRadius*dotRadius:
					img.SetNRGBA(x, y, dotColor) // a pixel off the canvas is ignored
				case d <= ringOutside*ringOutside:
					img.SetNRGBA(x, y, ringColor)
				}
			}
		}
	}
	return encode(img)
}

// canvas is the logo centered on a transparent square.
func canvas() *image.NRGBA {
	logo, err := png.Decode(bytes.NewReader(logoPNG))
	if err != nil {
		panic("icon: embedded logo.png: " + err.Error()) // a broken build, not a runtime condition
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	b := logo.Bounds()
	at := image.Pt((size-b.Dx())/2, (size-b.Dy())/2)
	draw.Draw(img, image.Rectangle{Min: at, Max: at.Add(b.Size())}, logo, b.Min, draw.Src)
	return img
}

func encode(img image.Image) []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic("icon: encode PNG: " + err.Error()) // encoding into memory does not fail
	}
	return buf.Bytes()
}
