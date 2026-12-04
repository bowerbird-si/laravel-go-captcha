package draw

import (
	"image"
	"slices"
)

func mapRGB(img *image.RGBA, apply func(byte) byte) {
	for pixel := range slices.Chunk(img.Pix, 4) {
		for i := range 3 {
			pixel[i] = apply(pixel[i])
		}
	}
}

func invert(img *image.RGBA) {
	mapRGB(img, func(v byte) byte { return 255 - v })
}

func contrast(img *image.RGBA, level int) {
	if level == 0 {
		return
	}
	factor := float64(100-level) / 100
	factor *= factor
	var table [256]byte
	for v := range table {
		table[v] = channel((float64(v)-127.5)*factor + 127.5)
	}
	mapRGB(img, func(v byte) byte { return table[v] })
}

func sharpen(img *image.RGBA, level int) {
	// Intervention's GD filter uses negative weights around the centre and
	// chooses the centre weight so that the kernel sums to one.
	corner, edge := 0.0, -float64(level)*0.025
	if level >= 10 {
		corner = -float64(level) * 0.01
	}
	convolve(img, [9]float64{
		corner, edge, corner,
		edge, 1 - 4*corner - 4*edge, edge,
		corner, edge, corner,
	})
}

func blur(img *image.RGBA) {
	convolve(img, [9]float64{
		1.0 / 16, 2.0 / 16, 1.0 / 16,
		2.0 / 16, 4.0 / 16, 2.0 / 16,
		1.0 / 16, 2.0 / 16, 1.0 / 16,
	})
}

func convolve(img *image.RGBA, kernel [9]float64) {
	src := slices.Clone(img.Pix)
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	for y := range h {
		for x := range w {
			var sum [3]float64
			for i, weight := range kernel {
				nx, ny := min(max(x+i%3-1, 0), w-1), min(max(y+i/3-1, 0), h-1)
				at := ny*img.Stride + nx*4
				for c := range sum {
					sum[c] += float64(src[at+c]) * weight
				}
			}
			at := y*img.Stride + x*4
			for c, value := range sum {
				img.Pix[at+c] = channel(value)
			}
		}
	}
}

func channel(v float64) byte { return byte(min(max(v, 0), 255)) }
