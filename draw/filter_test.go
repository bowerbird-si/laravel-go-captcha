package draw

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"os"
	"strconv"
	"testing"
)

func TestFiltersMatchGD(t *testing.T) {
	var fixture struct {
		Width, Height           int
		Input                   [][3]uint8
		Contrast, Sharpen, Blur map[string][][3]uint8
	}
	data, err := os.ReadFile("testdata/gd/pixels.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, filter := range []struct {
		name  string
		want  map[string][][3]uint8
		apply func(*image.RGBA, int)
	}{
		{"contrast", fixture.Contrast, contrast},
		{"sharpen", fixture.Sharpen, sharpen},
		{"blur", fixture.Blur, func(img *image.RGBA, times int) {
			for range times {
				blur(img)
			}
		}},
	} {
		for value, want := range filter.want {
			t.Run(fmt.Sprintf("%s/%s", filter.name, value), func(t *testing.T) {
				level, err := strconv.Atoi(value)
				if err != nil {
					t.Fatal(err)
				}
				img := image.NewRGBA(image.Rect(0, 0, fixture.Width, fixture.Height))
				for i, pixel := range fixture.Input {
					img.SetRGBA(i%fixture.Width, i/fixture.Width, color.RGBA{R: pixel[0], G: pixel[1], B: pixel[2], A: 255})
				}
				filter.apply(img, level)
				// GD uses single precision in convolution, which can truncate
				// a value one level below or above our double-precision result.
				const tolerance = 1
				for i, pixel := range want {
					for c, expected := range pixel {
						got := img.Pix[i*4+c]
						if delta := int(got) - int(expected); delta < -tolerance || delta > tolerance {
							t.Errorf("pixel (%d,%d) channel %d: Go %d, GD %d", i%fixture.Width, i/fixture.Width, c, got, expected)
						}
					}
				}
			})
		}
	}
}
