package draw

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"testing"
	"testing/fstest"

	"golang.org/x/image/font/gofont/goregular"
)

func TestTransparentCanvasCompositesOverWhite(t *testing.T) {
	transparent := image.NewNRGBA(image.Rect(0, 0, 80, 40))
	for y := 0; y < 40; y++ {
		for x := 40; x < 80; x++ {
			transparent.SetNRGBA(x, y, color.NRGBA{R: 10, G: 60, B: 110, A: 128})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, transparent); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		bgImage   bool
		wantRight [3]int
	}{
		{"fill", false, [3]int{255, 255, 255}},
		{"PNG", true, [3]int{132, 157, 182}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := alphaDrawProfile()
			p.BgImage, p.BgColor = tc.bgImage, "transparent"
			sources := Assets{
				FS: fstest.MapFS{
					"transparent.png": {Data: encoded.Bytes()},
					"font.ttf":        {Data: goregular.TTF},
				},
				Fonts: []string{"font.ttf"}, Backgrounds: []string{"transparent.png"},
			}
			img, err := jpeg.Decode(bytes.NewReader(renderAlphaJPEG(t, p, sources)))
			if err != nil {
				t.Fatal(err)
			}
			for x, want := range map[int][3]int{8: {255, 255, 255}, 72: tc.wantRight} {
				r, g, b, _ := img.At(x, 8).RGBA()
				got := [3]int{int(r >> 8), int(g >> 8), int(b >> 8)}
				for i, v := range got {
					if d := v - want[i]; d < -2 || d > 2 {
						t.Errorf("pixel (%d,8) = %v, want %v", x, got, want)
						break
					}
				}
			}
		})
	}
}

func TestRenderedLineCountAndColor(t *testing.T) {
	p := alphaDrawProfile()
	p.Lines, p.LineColor, p.LineWidth = 2, "#f02c50", 3
	want := alphaTestCanvas(image.White)
	ink := color.NRGBA{R: 240, G: 44, B: 80, A: 255}
	// The fixed seed gives three lines, including a third whose start is outside the canvas.
	stroke(want, 8, 33, 73, 6, 3, ink)
	stroke(want, 30, 15, 44, 3, 3, ink)
	stroke(want, 82, 23, 29, 31, 3, ink)
	assertAlphaJPEG(t, p, want)
}

func TestRenderedFilterOrderWithInvert(t *testing.T) {
	p := alphaDrawProfile()
	p.BgColor, p.LineColor, p.LineWidth = "#913f76", "#2c91c5", 3
	p.Contrast, p.Sharpen, p.Invert, p.Blur = 24, 37, true, 2

	want := alphaTestCanvas(image.NewUniform(color.RGBA{R: 145, G: 63, B: 118, A: 255}))
	contrast(want, -24)
	stroke(want, 8, 33, 73, 6, 3, color.NRGBA{R: 44, G: 145, B: 197, A: 255})
	sharpen(want, 37)
	invert(want)
	blur(want)
	blur(want)
	assertAlphaJPEG(t, p, want)
}

func alphaDrawProfile() Profile {
	return Profile{
		Width: 80, Height: 40, Length: 3, Quality: 100,
		BgColor: "white", LineColor: "transparent", LineWidth: 1,
	}
}

func alphaDrawAssets() Assets {
	return Assets{Fonts: []string{"../assets/fonts/Roboto_regular.ttf"}, Backgrounds: []string{"../assets/backgrounds/01.png"}}
}

func renderAlphaJPEG(t *testing.T, p Profile, assets Assets) []byte {
	t.Helper()
	r, err := New(map[string]Profile{"test": p}, assets)
	if err != nil {
		t.Fatal(err)
	}
	data, err := r.Render("test", nil, [32]byte{18})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func alphaTestCanvas(base image.Image) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 80, 40))
	draw.Draw(img, img.Bounds(), base, image.Point{}, draw.Src)
	return img
}

func assertAlphaJPEG(t *testing.T, p Profile, want image.Image) {
	t.Helper()
	got := renderAlphaJPEG(t, p, alphaDrawAssets())
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, want, &jpeg.Options{Quality: p.Quality}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, encoded.Bytes()) {
		t.Fatal("rendered JPEG differs from the expected composition")
	}
}
