package draw

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
)

func readGDReference(t *testing.T, name string, fixture any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "testdata", "conformance", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, fixture); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func TestFiltersMatchGD(t *testing.T) {
	var fixture struct {
		Input struct {
			Width, Height int
			Pixels        [][3]uint8
		}
		Cases []struct {
			Operation            string
			Level, Width, Height int
			Pixels               [][3]uint8
		}
	}
	readGDReference(t, "gd_filters.json", &fixture)
	src := image.NewRGBA(image.Rect(0, 0, fixture.Input.Width, fixture.Input.Height))
	if len(fixture.Input.Pixels) != fixture.Input.Width*fixture.Input.Height {
		t.Fatal("invalid number of input pixels")
	}
	for i, pixel := range fixture.Input.Pixels {
		src.SetRGBA(i%fixture.Input.Width, i/fixture.Input.Width, color.RGBA{R: pixel[0], G: pixel[1], B: pixel[2], A: 255})
	}

	for _, tc := range fixture.Cases {
		name := tc.Operation
		wantSize := src.Bounds().Size()
		switch tc.Operation {
		case "contrast", "sharpen", "blur":
			name = fmt.Sprintf("%s/%d", tc.Operation, tc.Level)
		case "resize":
			name = fmt.Sprintf("resize/%dx%d", tc.Width, tc.Height)
			wantSize = image.Pt(tc.Width, tc.Height)
		}
		t.Run(name, func(t *testing.T) {
			img := image.NewRGBA(src.Bounds())
			copy(img.Pix, src.Pix)
			switch tc.Operation {
			case "contrast":
				// The fixture records Intervention's public level, which it negates for GD.
				contrast(img, -tc.Level)
			case "sharpen":
				sharpen(img, tc.Level)
			case "blur":
				for range tc.Level {
					blur(img)
				}
			case "invert":
				invert(img)
			case "resize":
				img = resizeBackground(img, wantSize)
			default:
				t.Fatalf("unknown GD operation %q", tc.Operation)
			}
			if got := img.Bounds().Size(); got != wantSize {
				t.Fatalf("image size = %v, want %v", got, wantSize)
			}
			if len(tc.Pixels) != wantSize.X*wantSize.Y {
				t.Fatal("invalid number of reference pixels")
			}
			// GD's floating-point rounding in convolution and resampling
			// can move a channel by one level.
			const tolerance = 1
			worst := 0
			for i, pixel := range tc.Pixels {
				x, y := i%wantSize.X, i/wantSize.X
				at := img.PixOffset(x, y)
				for c, expected := range pixel {
					got := img.Pix[at+c]
					delta := int(got) - int(expected)
					worst = max(worst, delta, -delta)
					if delta < -tolerance || delta > tolerance {
						t.Errorf("pixel (%d,%d) channel %d: Go %d, GD %d", x, y, c, got, expected)
					}
				}
			}
			t.Logf("largest channel difference: %d", worst)
		})
	}
}
