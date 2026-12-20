package trayicon

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"testing"
)

func logoPixel(size int, x, y float64) (int, int) {
	px := int(math.Floor((x - viewMin) / viewSpan * float64(size)))
	py := int(math.Floor((y - viewMin) / viewSpan * float64(size)))
	return px, py
}

func decodeNRGBA(t *testing.T, data []byte) *image.NRGBA {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("png.Decode: %v", err)
	}
	nrgba, ok := img.(*image.NRGBA)
	if !ok {
		t.Fatalf("decoded image is %T, want *image.NRGBA", img)
	}
	return nrgba
}

func TestDarwinTemplateIcon(t *testing.T) {
	data := PNG("darwin", false)
	img := decodeNRGBA(t, data)
	if img.Bounds().Dx() != 36 || img.Bounds().Dy() != 36 {
		t.Fatalf("size = %dx%d, want 36x36", img.Bounds().Dx(), img.Bounds().Dy())
	}
	// Corners must stay transparent.
	for _, pt := range [][2]int{{0, 0}, {35, 0}, {0, 35}, {35, 35}} {
		if c := img.NRGBAAt(pt[0], pt[1]); c.A != 0 {
			t.Errorf("corner (%d,%d) alpha = %d, want 0", pt[0], pt[1], c.A)
		}
	}
	// Template pixels must always be pure black with alpha.
	for y := range 36 {
		for x := range 36 {
			c := img.NRGBAAt(x, y)
			if c.R != 0 || c.G != 0 || c.B != 0 {
				t.Fatalf("template pixel (%d,%d) = %+v, want pure black", x, y, c)
			}
		}
	}
	// Vertical stem near top should be opaque.
	sx, sy := logoPixel(36, 512, 300)
	if c := img.NRGBAAt(sx, sy); c.A < 240 {
		t.Errorf("stem pixel (%d,%d) alpha = %d, want >= 240", sx, sy, c.A)
	}
	// Knockout gap just above the bottom copy stroke should stay clear.
	gx, gy := logoPixel(36, 512, 634)
	if c := img.NRGBAAt(gx, gy); c.A > 40 {
		t.Errorf("knockout gap pixel (%d,%d) alpha = %d, want <= 40", gx, gy, c.A)
	}
	// Bottom copy stroke itself should be opaque.
	cx, cy := logoPixel(36, 512, 692)
	if c := img.NRGBAAt(cx, cy); c.A < 240 {
		t.Errorf("copy stroke pixel (%d,%d) alpha = %d, want >= 240", cx, cy, c.A)
	}
}

func TestWindowsAdaptiveIcons(t *testing.T) {
	light := decodeNRGBA(t, PNG("windows", false))
	dark := decodeNRGBA(t, PNG("windows", true))
	for name, img := range map[string]*image.NRGBA{"light": light, "dark": dark} {
		if img.Bounds().Dx() != 32 || img.Bounds().Dy() != 32 {
			t.Fatalf("%s size = %dx%d, want 32x32", name, img.Bounds().Dx(), img.Bounds().Dy())
		}
		// Bottom stroke must be vermilion in both light and dark modes.
		cx, cy := logoPixel(32, 512, 692)
		c := img.NRGBAAt(cx, cy)
		if c.A < 240 || c.R < 200 || int(c.R) <= int(c.G)*2 {
			t.Errorf("%s copy stroke pixel = %+v, want opaque vermilion", name, c)
		}
	}
	// Main stem ink must be dark on light taskbar and bright on dark taskbar.
	sx, sy := logoPixel(32, 512, 300)
	lc := light.NRGBAAt(sx, sy)
	dc := dark.NRGBAAt(sx, sy)
	if lc.A < 240 || lc.R > 80 {
		t.Errorf("light taskbar stem = %+v, want dark ink", lc)
	}
	if dc.A < 240 || dc.R < 200 {
		t.Errorf("dark taskbar stem = %+v, want light ink", dc)
	}
}
