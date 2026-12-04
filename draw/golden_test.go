package draw_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"

	"github.com/bowerbird-si/laravel-go-captcha/assets"
	captchaDraw "github.com/bowerbird-si/laravel-go-captcha/draw"
)

var (
	update     = flag.Bool("update", false, "regenerate golden JPEGs")
	phpSamples = flag.String("php-samples", "", "write the comparison sheet from golden JPEGs and this directory of PHP samples")
)

func sourceAssets() captchaDraw.Assets {
	if assets.FS() != nil {
		return captchaDraw.Assets{}
	}
	return captchaDraw.Assets{
		Fonts: []string{"../assets/fonts"}, Backgrounds: []string{"../assets/backgrounds"},
	}
}

func TestGoldenProfiles(t *testing.T) {
	// TestShippedProfilesMatchPHP checks these same fixtures against the Go
	// profile constructors. The drawing tests are independent of Laravel.
	var fixture struct {
		Profiles map[string]captchaDraw.Profile
	}
	err := json.Unmarshal(read(t, "../testdata/conformance/profiles.json"), &fixture)
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := captchaDraw.New(fixture.Profiles, sourceAssets())
	if err != nil {
		t.Fatal(err)
	}
	names := slices.Sorted(maps.Keys(fixture.Profiles))
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			p := fixture.Profiles[name]
			answer := "rd7qx4n5s"
			if name == "inverse" {
				answer = "rD7Qx"
			}
			text := strings.Split(answer[:p.Length], "")
			seed := [32]byte{9, 41, 12, 72}
			got, err := renderer.Render(name, text, seed)
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join("testdata/golden", name+".jpg")
			if *update {
				write(t, file, got)
			}
			if diff := maxPixelDiff(t, got, read(t, file)); diff > goldenTolerance {
				t.Fatalf("image differs from %s by up to %d per channel (use -update to regenerate)", file, diff)
			}
			config, err := jpeg.DecodeConfig(bytes.NewReader(got))
			if err != nil || config.Width != p.Width || config.Height != p.Height {
				t.Fatalf("JPEG config = %+v, %v; want dimensions %dx%d", config, err, p.Width, p.Height)
			}
		})
	}
	if *phpSamples != "" {
		makeSheet(t, names, *phpSamples)
	}
}

// goldenTolerance absorbs JPEG encoder and rasterizer changes between Go
// versions. A change in the drawing itself moves pixels by far more.
const goldenTolerance = 8

// maxPixelDiff decodes two JPEGs of the same size and returns the largest
// difference in any colour channel.
func maxPixelDiff(t *testing.T, a, b []byte) int {
	t.Helper()
	ia, err := jpeg.Decode(bytes.NewReader(a))
	if err != nil {
		t.Fatal(err)
	}
	ib, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if ia.Bounds() != ib.Bounds() {
		t.Fatalf("image size %v, golden %v", ia.Bounds(), ib.Bounds())
	}
	worst := 0
	for y := ia.Bounds().Min.Y; y < ia.Bounds().Max.Y; y++ {
		for x := ia.Bounds().Min.X; x < ia.Bounds().Max.X; x++ {
			r1, g1, b1, _ := ia.At(x, y).RGBA()
			r2, g2, b2, _ := ib.At(x, y).RGBA()
			for _, d := range []int{int(r1>>8) - int(r2>>8), int(g1>>8) - int(g2>>8), int(b1>>8) - int(b2>>8)} {
				worst = max(worst, d, -d)
			}
		}
	}

	return worst
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
}

func makeSheet(t *testing.T, names []string, samples string) {
	t.Helper()
	const gutter = 16
	var rows [][2]image.Image
	width, height := 0, 3*gutter
	for _, name := range names {
		var row [2]image.Image
		for i, path := range []string{
			filepath.Join("testdata/golden", name+".jpg"),
			filepath.Join(samples, name+".jpg"),
		} {
			img, err := jpeg.Decode(bytes.NewReader(read(t, path)))
			if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			row[i] = img
			width = max(width, img.Bounds().Dx())
		}
		height += max(row[0].Bounds().Dy(), row[1].Bounds().Dy()) + 2*gutter
		rows = append(rows, row)
	}
	sheet := image.NewRGBA(image.Rect(0, 0, 2*width+3*gutter, height))
	draw.Draw(sheet, sheet.Bounds(), image.NewUniform(color.RGBA{R: 246, G: 247, B: 250, A: 255}), image.Point{}, draw.Src)
	d := font.Drawer{Dst: sheet, Src: image.Black, Face: basicfont.Face7x13}
	d.Dot = fixed.P(gutter, gutter+6)
	d.DrawString("Go")
	d.Dot = fixed.P(width+2*gutter, gutter+6)
	d.DrawString("PHP")
	y := 3 * gutter
	for i, row := range rows {
		d.Dot = fixed.P(gutter, y-4)
		d.DrawString(names[i])
		for col, img := range row {
			point := image.Pt(gutter+col*(width+gutter), y)
			draw.Draw(sheet, image.Rectangle{Min: point, Max: point.Add(img.Bounds().Size())}, img, img.Bounds().Min, draw.Src)
		}
		y += max(row[0].Bounds().Dy(), row[1].Bounds().Dy()) + 2*gutter
	}

	var out bytes.Buffer
	if err := png.Encode(&out, sheet); err != nil {
		t.Fatal(err)
	}
	write(t, "testdata/sheet.png", out.Bytes())
}

func TestFillAndInvert(t *testing.T) {
	profile := captchaDraw.Profile{
		Width: 40, Height: 20, Length: 1, Quality: 100,
		BgColor: "rgb(10,20,30)", LineColor: "transparent", LineWidth: 1,
		Invert: true,
	}
	renderer, err := captchaDraw.New(map[string]captchaDraw.Profile{"test": profile}, sourceAssets())
	if err != nil {
		t.Fatal(err)
	}
	data, err := renderer.Render("test", nil, [32]byte{})
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	got := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA)
	for i, want := range []uint8{245, 235, 225} {
		v := []uint8{got.R, got.G, got.B}[i]
		if delta := int(v) - int(want); delta < -2 || delta > 2 {
			t.Errorf("channel %d = %d, want %d after invert (±2 for JPEG)", i, v, want)
		}
	}
}

func TestQualityAffectsJPEG(t *testing.T) {
	high := captchaDraw.Profile{
		Width: 100, Height: 40, Length: 5, Quality: 100, BgImage: true,
		BgColor: "white", LineColor: "black", LineWidth: 2, Lines: 4, Angle: 15,
	}
	low := high
	low.Quality = 25
	renderer, err := captchaDraw.New(map[string]captchaDraw.Profile{"high": high, "low": low}, sourceAssets())
	if err != nil {
		t.Fatal(err)
	}
	text, seed := strings.Split("abc21", ""), [32]byte{12}
	a, err := renderer.Render("high", text, seed)
	if err != nil {
		t.Fatal(err)
	}
	b, err := renderer.Render("low", text, seed)
	if err != nil {
		t.Fatal(err)
	}
	if len(a) <= len(b) {
		t.Fatalf("JPEG at quality 100 had %d bytes; quality 25 had %d", len(a), len(b))
	}
}
