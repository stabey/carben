// Package trayicon draws Carben's tray icon (the character 本 from 复写本,
// matching docs/logo.svg) in pure Go. macOS gets a monochrome template icon
// that AppKit tints for light and dark menu bars; Windows and Linux get a
// taskbar-adapted icon keeping the signature vermilion copy stroke.
package trayicon

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"
)

const (
	viewMin  = 184.0
	viewSpan = 656.0 // maps [184..840] of the 1024x1024 logo space onto the icon

	strokeRadius = 42.0
	gapRadius    = 74.0
)

type vec2 struct{ x, y float64 }
type segment struct{ a, b vec2 }

var (
	mainSegments = buildMainSegments()
	gapSegment   = segment{vec2{408, 692}, vec2{616, 692}}
	copySegment  = segment{vec2{412, 692}, vec2{612, 692}}

	cacheOnce [3]sync.Once
	cachePNG  [3][]byte
)

func buildMainSegments() []segment {
	segs := []segment{
		{vec2{260, 386}, vec2{764, 386}}, // top horizontal bar
		{vec2{512, 224}, vec2{512, 800}}, // center vertical stem
	}
	segs = appendQuad(segs, vec2{512, 396}, vec2{436, 560}, vec2{268, 654}, 16)
	segs = appendQuad(segs, vec2{512, 396}, vec2{588, 560}, vec2{756, 654}, 16)
	return segs
}

func appendQuad(segs []segment, p0, p1, p2 vec2, steps int) []segment {
	prev := p0
	for i := 1; i <= steps; i++ {
		t := float64(i) / float64(steps)
		u := 1 - t
		cur := vec2{
			x: u*u*p0.x + 2*u*t*p1.x + t*t*p2.x,
			y: u*u*p0.y + 2*u*t*p1.y + t*t*p2.y,
		}
		segs = append(segs, segment{prev, cur})
		prev = cur
	}
	return segs
}

// PNG returns a cached PNG-encoded tray icon suitable for goos and taskbar
// appearance. On darwin it returns a 36x36 monochrome template PNG; on other
// platforms it returns a 32x32 colored PNG adapted for light or dark taskbars.
func PNG(goos string, dark bool) []byte {
	idx := 1 // light colored
	size, template := 32, false
	switch {
	case goos == "darwin":
		idx, size, template = 0, 36, true
	case dark:
		idx, size, template = 2, 32, false
	}
	cacheOnce[idx].Do(func() {
		img := Render(size, template, dark)
		var buf bytes.Buffer
		_ = png.Encode(&buf, img)
		cachePNG[idx] = buf.Bytes()
	})
	return cachePNG[idx]
}

// Render rasterizes the 本 tray icon into a square NRGBA image of size×size
// pixels. When template is true, pixels are pure black with anti-aliased alpha.
func Render(size int, template, dark bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	if size <= 0 {
		return img
	}
	pxUnit := viewSpan / float64(size)

	var mainInk, copyInk color.NRGBA
	switch {
	case template:
		mainInk = color.NRGBA{0, 0, 0, 255}
		copyInk = color.NRGBA{0, 0, 0, 255}
	case dark:
		mainInk = color.NRGBA{243, 240, 232, 255} // #f3f0e8
		copyInk = color.NRGBA{242, 92, 64, 255}   // #f25c40
	default:
		mainInk = color.NRGBA{36, 34, 32, 255}  // #242220
		copyInk = color.NRGBA{226, 73, 47, 255} // #e2492f
	}

	for py := range size {
		y := viewMin + (float64(py)+0.5)/float64(size)*viewSpan
		for px := range size {
			x := viewMin + (float64(px)+0.5)/float64(size)*viewSpan
			p := vec2{x, y}

			mainDist := math.Inf(1)
			for _, seg := range mainSegments {
				if d := distSegment(p, seg); d < mainDist {
					mainDist = d
				}
			}
			mainCov := coverage(mainDist-strokeRadius, pxUnit)
			if mainCov > 0 {
				gapCov := coverage(distSegment(p, gapSegment)-gapRadius, pxUnit)
				mainCov *= 1 - gapCov
			}
			copyCov := coverage(distSegment(p, copySegment)-strokeRadius, pxUnit)

			outA := copyCov + mainCov*(1-copyCov)
			if outA <= 0 {
				continue
			}
			if template {
				img.SetNRGBA(px, py, color.NRGBA{0, 0, 0, toByte(outA)})
				continue
			}
			wMain := mainCov * (1 - copyCov)
			r := (float64(copyInk.R)*copyCov + float64(mainInk.R)*wMain) / outA
			g := (float64(copyInk.G)*copyCov + float64(mainInk.G)*wMain) / outA
			b := (float64(copyInk.B)*copyCov + float64(mainInk.B)*wMain) / outA
			img.SetNRGBA(px, py, color.NRGBA{
				R: uint8(math.Round(r)),
				G: uint8(math.Round(g)),
				B: uint8(math.Round(b)),
				A: toByte(outA),
			})
		}
	}
	return img
}

func distSegment(p vec2, s segment) float64 {
	dx, dy := s.b.x-s.a.x, s.b.y-s.a.y
	lenSq := dx*dx + dy*dy
	if lenSq == 0 {
		return math.Hypot(p.x-s.a.x, p.y-s.a.y)
	}
	t := ((p.x-s.a.x)*dx + (p.y-s.a.y)*dy) / lenSq
	t = max(0, min(1, t))
	projX, projY := s.a.x+t*dx, s.a.y+t*dy
	return math.Hypot(p.x-projX, p.y-projY)
}

func coverage(signedDist, pxUnit float64) float64 {
	return max(0, min(1, 0.5-signedDist/pxUnit))
}

func toByte(v float64) uint8 {
	return uint8(math.Round(max(0, min(1, v)) * 255))
}
