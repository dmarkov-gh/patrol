package web

import (
	"bytes"
	goflag "flag"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

var update = goflag.Bool("update", false, "rewrite appfiles/*.png")

// A rounded rectangle in hundredths of the viewBox; a circle is one whose radius is half its side.
type iconShape struct {
	x, y, w, h, r int64
	rgb           uint32
	alpha         int64
}

func box(x, y, w, h, r int64, rgb uint32) iconShape { return iconShape{x, y, w, h, r, rgb, 255} }

func dot(cx, cy, r int64, rgb uint32) iconShape { return box(cx-r, cy-r, 2*r, 2*r, r, rgb) }

func faded(s iconShape, alpha int64) iconShape {
	s.alpha = alpha

	return s
}

// patrol's robot as ui/src/scene/critter draws it, upright with open eyes, back to front.
func iconShapes() []iconShape {
	const body, dark, light, hand = 0x8e9bb4, 0x566178, 0xe1e7f1, 0x7b8aa8

	const green, cheek, ink, white = 0xa6e3a1, 0xff8fa3, 0x1b1b22, 0xffffff

	shapes := []iconShape{
		// Feet, torso, panel and its lights.
		box(2300, 4450, 500, 500, 150, dark), box(3600, 4450, 500, 500, 150, dark),
		box(2050, 3050, 2300, 1600, 500, body), box(2500, 3500, 1400, 700, 250, dark),
		dot(2850, 3850, 125, green), faded(dot(3200, 3850, 125, green), 77), faded(dot(3550, 3850, 125, green), 77),
		// Arms.
		box(1650, 3200, 420, 1100, 210, dark), dot(1860, 4400, 240, hand),
		box(4330, 3200, 420, 1100, 210, dark), dot(4540, 4400, 240, hand),
		// Antenna, ears and head.
		box(3120, 370, 160, 810, 80, dark), dot(3200, 400, 240, green),
		box(1450, 1700, 500, 900, 200, dark), box(4450, 1700, 500, 900, 200, dark),
		box(1850, 1050, 2700, 2200, 600, body),
	}

	for _, x := range []int64{2650, 3750} {
		shapes = append(shapes, dot(x, 2100, 250, white), dot(x+50, 2160, 160, ink), dot(x+110, 2080, 60, white))
	}

	// Mouth grille and cheeks.
	shapes = append(shapes, box(2600, 2500, 1200, 460, 140, dark))
	for _, x := range []int64{2860, 3160, 3460} {
		shapes = append(shapes, box(x, 2540, 80, 380, 0, light))
	}

	return append(shapes, faded(dot(2250, 2600, 200, cheek), 115), faded(dot(4150, 2600, 200, cheek), 115))
}

// drawIcon renders viewBox `2 -3.5 60 60` in integers, so every arch gives the same pixels.
func drawIcon(size int) *image.RGBA {
	const samples, ground = 4, 0x313244

	// d scales the shapes so that each sample's centre is a whole number.
	n := int64(size) * samples
	d := 2 * n
	shapes := iconShapes()
	img := image.NewRGBA(image.Rect(0, 0, size, size))

	at := func(i int64, origin int64) int64 { return origin*d + (2*i+1)*6000 }

	for y := range size {
		for x := range size {
			var sum [3]int64

			for j := range int64(samples * samples) {
				px := at(int64(x)*samples+j%samples, 200)
				py := at(int64(y)*samples+j/samples, -350)
				c := rgbOf(ground)

				for _, s := range shapes {
					if !s.holds(px, py, d) {
						continue
					}

					for k, v := range rgbOf(s.rgb) {
						c[k] = (v*s.alpha + c[k]*(255-s.alpha) + 127) / 255
					}
				}

				for k := range sum {
					sum[k] += c[k]
				}
			}

			avg := func(v int64) uint8 { return uint8((v + samples*samples/2) / (samples * samples)) } //nolint:gosec // ≤ 255
			img.SetRGBA(x, y, color.RGBA{avg(sum[0]), avg(sum[1]), avg(sum[2]), 255})
		}
	}

	return img
}

func rgbOf(v uint32) [3]int64 {
	return [3]int64{int64(v >> 16 & 0xff), int64(v >> 8 & 0xff), int64(v & 0xff)}
}

func (s *iconShape) holds(px, py, d int64) bool {
	x0, y0, x1, y1, r := s.x*d, s.y*d, (s.x+s.w)*d, (s.y+s.h)*d, s.r*d
	if px < x0 || px > x1 || py < y0 || py > y1 {
		return false
	}

	dx, dy := max(x0+r-px, px-(x1-r), 0), max(y0+r-py, py-(y1-r), 0)

	return dx*dx+dy*dy <= r*r
}

func TestAppIconsFresh(t *testing.T) {
	t.Parallel()

	for name, size := range map[string]int{"apple-touch-icon.png": 180, "icon-192.png": 192, "icon-512.png": 512} {
		want, path := drawIcon(size), filepath.Join("appfiles", name)

		if *update {
			var b bytes.Buffer
			if err := png.Encode(&b, want); err != nil {
				t.Fatal(err)
			}

			if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		got, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}

		if !samePixels(got, want) {
			t.Errorf("%s is stale: rerun with -update", name)
		}
	}
}

func samePixels(a, b image.Image) bool {
	if a.Bounds() != b.Bounds() {
		return false
	}

	for y := range a.Bounds().Dy() {
		for x := range a.Bounds().Dx() {
			r1, g1, b1, a1 := a.At(x, y).RGBA()
			r2, g2, b2, a2 := b.At(x, y).RGBA()

			if r1 != r2 || g1 != g2 || b1 != b2 || a1 != a2 {
				return false
			}
		}
	}

	return true
}
