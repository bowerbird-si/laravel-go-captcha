package draw

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/vector"
)

func TestGlyphBoundsMatchGD(t *testing.T) {
	var fixture struct {
		FontFile                       string
		Width, Height, Left, Top, Size int
		Cases                          []struct {
			Text   string
			Angle  float64
			Bounds [4]int
		}
	}
	readGDReference(t, "gd_glyphs.json", &fixture)
	// Read the source asset so this also runs with captcha_noassets.
	data, err := os.ReadFile(filepath.Join("..", "assets", "fonts", fixture.FontFile))
	if err != nil {
		t.Fatal(err)
	}
	f, err := sfnt.Parse(data)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range fixture.Cases {
		t.Run(fmt.Sprintf("%s/%g", tc.Text, tc.Angle), func(t *testing.T) {
			img := image.NewRGBA(image.Rect(0, 0, fixture.Width, fixture.Height))
			draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
			err := drawGlyph(img, new(vector.Rasterizer), f, new(sfnt.Buffer), tc.Text, fixture.Size,
				fixture.Left, fixture.Top, tc.Angle, color.NRGBA{A: 255})
			if err != nil {
				t.Fatal(err)
			}
			// The reference bounds are inclusive and count pixels with red below 128.
			got := [4]int{fixture.Width, fixture.Height, -1, -1}
			for y := range fixture.Height {
				for x := range fixture.Width {
					if img.RGBAAt(x, y).R < 128 {
						got = [4]int{min(got[0], x), min(got[1], y), max(got[2], x), max(got[3], y)}
					}
				}
			}
			if got[2] == -1 {
				t.Fatal("glyph produced no ink")
			}
			worst := 0
			for i, want := range tc.Bounds {
				delta := got[i] - want
				worst = max(worst, delta, -delta)
			}
			// Go uses unhinted outlines and x/image coverage, which can
			// put the 50% ink edge up to two pixels from GD/FreeType.
			const tolerance = 2
			t.Logf("Go %v, GD %v, largest edge difference: %d px", got, tc.Bounds, worst)
			if worst > tolerance {
				t.Errorf("largest edge difference %d px exceeds tolerance of %d px", worst, tolerance)
			}
		})
	}
}
