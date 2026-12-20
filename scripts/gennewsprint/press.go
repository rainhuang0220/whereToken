package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand"
)

// The same transparent plate lands on live type and on the curved sheet.
// Pale fibres interrupt ink, charcoal flecks interrupt the stock. One texel
// is half a CSS pixel. All marks, including the angled screen, wrap at n.
func pressPlate(scan image.Image) ([]byte, error) {
	const n = 768
	b := scan.Bounds()
	pulp := resizeWrap(heightPlane(scan), b.Dx(), b.Dy(), n, n)
	relief := unitFiber(highpass(pulp, n, n, 3), n*n)
	rng := rand.New(rand.NewSource(613))
	// Trace short, tapered fibres with an offset shadow on the lee side.
	// The larger strands are much rarer than the flecks.
	lay := func(x, y, gain float64) {
		i, j := int(math.Floor(x)), int(math.Floor(y))
		u, v := x-float64(i), y-float64(j)
		for dy, wy := range [2]float64{1 - v, v} {
			for dx, wx := range [2]float64{1 - u, u} {
				relief[((j+dy+n)%n)*n+(i+dx+n)%n] += gain * wx * wy
			}
		}
	}
	for i := 0; i < 12700; i++ {
		x, y := rng.Float64()*n, rng.Float64()*n
		a := rng.Float64() * 2 * math.Pi
		bend := rng.NormFloat64() * .55
		length := 5 + int(33*math.Pow(rng.Float64(), 3))
		gain := 29 + 58*rng.Float64()
		if i%6 == 0 {
			gain *= -.76
		}
		for j := 0; j < length; j++ {
			t := (float64(j) + .5) / float64(length)
			s, c := math.Sincos(a + t*bend)
			pressure := gain * math.Sin(t*math.Pi)
			lay(x+.85, y+1.14, -.69*pressure)
			lay(x, y, pressure)
			x += c
			y += s
		}
	}
	colors := color.Palette{color.NRGBA{}}
	for _, alpha := range []uint8{4, 9, 13, 19, 26, 37, 54} {
		colors = append(colors, color.NRGBA{49, 37, 29, alpha})
	}
	for _, alpha := range []uint8{7, 14, 22, 31, 41, 55, 76, 97} {
		colors = append(colors, color.NRGBA{255, 251, 242, alpha})
	}
	img := image.NewPaletted(image.Rect(0, 0, n, n), colors)
	for i, sample := range relief {
		x, y := float64(i%n), float64(i/n)
		// A rotated 2.15 CSS px screen. Modulate the missing ink at
		// interstices, keeping a connected dark core even on small glyphs.
		screen := math.Cos((2*x+y)*math.Pi/4.8) + math.Cos((2*y-x)*math.Pi/4.8)
		v := sample*.75 + 6*rng.NormFloat64() + 29*math.Max(0, screen-.9)
		if v > 7 {
			img.Pix[i] = 8 + uint8(math.Min(7, (v-7)/7))
		} else if v < -5 {
			img.Pix[i] = 1 + uint8(math.Min(6, (-v-5)/9))
		}
	}
	var buf bytes.Buffer
	err := png.Encode(&buf, img)
	return buf.Bytes(), err
}
