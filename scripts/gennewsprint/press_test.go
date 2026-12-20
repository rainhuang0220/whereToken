package main

import (
	"bytes"
	"image"
	"image/png"
	"path/filepath"
	"testing"
)

func TestPressPlatePreservesPrintedType(t *testing.T) {
	scan, err := loadImage(filepath.Join("vendor", "Paper001_Displacement.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	bake := func() []byte {
		data, err := pressPlate(scan)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	data := bake()
	if !bytes.Equal(data, bake()) {
		t.Fatal("grain changed between prints of the same scan")
	}
	if len(data) > 256*1024 {
		t.Fatalf("grain plate exceeds 256 KiB (%d bytes)", len(data))
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Size() != image.Pt(768, 768) {
		t.Fatalf("grain pitch differs from the 384 CSS pixel tile at 2x: %v", img.Bounds())
	}
	var light, dark, clear int
	for y := 0; y < 768; y++ {
		for x := 0; x < 768; x++ {
			r, _, _, a := img.At(x, y).RGBA()
			switch {
			case a > 0x6666:
				t.Fatalf("grain obscures too much ink at (%d,%d)", x, y)
			case a == 0:
				clear++
			case r > a/2:
				light++
			default:
				dark++
			}
		}
	}
	if light == 0 || dark == 0 || clear == 0 {
		t.Fatalf("incomplete plate with %d highlights, %d shadows and %d clear pixels", light, dark, clear)
	}
}
