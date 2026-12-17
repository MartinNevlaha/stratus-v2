// Package icon holds the app's icons: the window and menu icon, and the tray
// icon with a dot that asks for attention.
//
// icon.png is the cloud glyph of frontend/public/logo.png, made once with
// Pillow 13:
//
//  1. Crop the box (44, 58, 115, 102) of logo.png (left, top, right, bottom;
//     right and bottom exclusive): the cloud left of the wordmark with its
//     faint edge, 71×44 px.
//  2. Key out the white with a soft edge. With d = 255 − min(R, G, B) and D
//     the largest d within 2 px, the coverage is m = (d − 2) / (D − 2)
//     clamped to [0, 1] (0 where D ≤ 2); alpha = min(1, m / 0.9), and each
//     channel is unmixed from white: c′ = 255 − (255 − c) / m, rounded and
//     clamped to 0–255. The white circuit lines inside the cloud become
//     see-through.
//  3. Resize to 224×139 with bicubic resampling (Pillow premultiplies alpha).
//  4. Paste at (16, 58) on a transparent 256×256 canvas and save as PNG.
package icon

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/draw"
	"image/png"
)

//go:embed icon.png
var iconPNG []byte

var (
	dotColor  = color.NRGBA{R: 0xf0, G: 0x88, B: 0x3e, A: 0xff}
	ringColor = color.NRGBA{R: 0x0d, G: 0x11, B: 0x17, A: 0xff} // the page background
)

// The attention dot: a disc centered at (dotX, dotY) inside a ring that keeps
// it apart from the cloud.
const (
	dotX, dotY  = 218, 38
	dotRadius   = 36
	ringOutside = dotRadius + 6
)

// AppIcon returns icon.png: the cloud glyph centered on a transparent
// 256×256 PNG.
func AppIcon() []byte {
	return iconPNG
}

// TrayIcon returns AppIcon; with attention it adds a #f0883e disc of radius 36
// centered at (218, 38) inside a 6 px #0d1117 ring.
func TrayIcon(attention bool) []byte {
	if !attention {
		return AppIcon()
	}
	src, err := png.Decode(bytes.NewReader(iconPNG))
	if err != nil {
		panic("icon: embedded icon.png: " + err.Error()) // a broken build, not a runtime condition
	}
	img := image.NewNRGBA(src.Bounds())
	draw.Draw(img, img.Bounds(), src, src.Bounds().Min, draw.Src)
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
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic("icon: encode PNG: " + err.Error()) // encoding into memory does not fail
	}
	return buf.Bytes()
}
