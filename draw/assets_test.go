package draw

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"

	"golang.org/x/image/font/gofont/goregular"
)

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.SetRGBA(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAssetCache(t *testing.T) {
	t.Run("deduplicates allocations", testAssetCacheDeduplicatesAllocations)
	t.Run("file size limit", testStartupRejectsOversizedAssetFiles)
	t.Run("aggregate pixel budget", testStartupCountsDecodedAndResizedPixelsAgainstOneBudget)
}

func testAssetCacheDeduplicatesAllocations(t *testing.T) {
	fsys := fstest.MapFS{
		"fonts/test.ttf": {Data: goregular.TTF},
		"bgs/test.png":   {Data: testPNG(t)},
	}
	loader, err := newLoader(Assets{FS: fsys, Fonts: []string{"fonts"}, Backgrounds: []string{"bgs"}})
	if err != nil {
		t.Fatal(err)
	}
	base, err := loader.fontSet(nil)
	if err != nil {
		t.Fatal(err)
	}
	override, err := loader.fontSet([]string{"fonts/test.ttf"})
	if err != nil {
		t.Fatal(err)
	}
	if base[0] != override[0] {
		t.Error("font was parsed again for the profile override")
	}
	first, err := loader.backgroundSet(nil, image.Pt(100, 40))
	if err != nil {
		t.Fatal(err)
	}
	same, err := loader.backgroundSet([]string{"bgs/test.png"}, image.Pt(100, 40))
	if err != nil {
		t.Fatal(err)
	}
	second, err := loader.backgroundSet(nil, image.Pt(60, 30))
	if err != nil {
		t.Fatal(err)
	}
	if first[0] != same[0] || first[0] == second[0] || second[0].Bounds().Size() != image.Pt(60, 30) {
		t.Error("expected one cached background per file and size")
	}
	if len(loader.backgrounds) != 1 {
		t.Error("expected one decoded background")
	}
}

func TestOversizedBackgroundRejectedBeforeDecode(t *testing.T) {
	data := testPNG(t)
	// Set the PNG header to an oversized width and fix its checksum. No data
	// for an image that wide exists, so Decode would fail for another reason.
	binary.BigEndian.PutUint32(data[16:20], maxBackgroundPixels)
	binary.BigEndian.PutUint32(data[29:33], crc32.ChecksumIEEE(data[12:29]))
	_, err := newLoader(Assets{
		FS: fstest.MapFS{
			"test.ttf": {Data: goregular.TTF},
			"wide.png": {Data: data},
		},
		Fonts: []string{"test.ttf"}, Backgrounds: []string{"wide.png"},
	})
	if err == nil || !strings.Contains(err.Error(), "pixel limit") {
		t.Fatalf("got %v, want the background size limit error", err)
	}
}

func testStartupRejectsOversizedAssetFiles(t *testing.T) {
	for _, name := range []string{"test.ttf", "test.png"} {
		t.Run(name, func(t *testing.T) {
			fsys := fstest.MapFS{
				"test.ttf": {Data: goregular.TTF},
				"test.png": {Data: testPNG(t)},
			}
			const limit = 8 << 20
			data := make([]byte, limit+1)
			copy(data, fsys[name].Data)
			fsys[name].Data = data
			_, err := New(nil, Assets{FS: fsys, Fonts: []string{"test.ttf"}, Backgrounds: []string{"test.png"}})
			if err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "8 MiB") {
				t.Fatalf("got %v, want the size limit error for %s", err, name)
			}
		})
	}
}

func testStartupCountsDecodedAndResizedPixelsAgainstOneBudget(t *testing.T) {
	// Four 4000×4000 files fit the budget exactly. Any additional
	// decoded file or profile resize must fail before allocating pixels.
	img := image.NewPaletted(image.Rect(0, 0, 4000, 4000), color.Palette{color.White})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"decode", "resize"} {
		t.Run(stage, func(t *testing.T) {
			fsys := fstest.MapFS{"test.ttf": {Data: goregular.TTF}}
			var profiles map[string]Profile
			n := 5
			if stage == "resize" {
				n = 4
				profiles = map[string]Profile{
					"default": {
						Width: 100, Height: 40, Length: 4, Quality: 80, LineWidth: 1,
						BgColor: "white", LineColor: "black",
					},
				}
			}
			for i := range n {
				fsys[fmt.Sprintf("bgs/%d.png", i)] = &fstest.MapFile{Data: buf.Bytes()}
			}
			_, err := New(profiles, Assets{FS: fsys, Fonts: []string{"test.ttf"}, Backgrounds: []string{"bgs"}})
			if err == nil || !strings.Contains(err.Error(), "64000000 pixel budget") {
				t.Fatalf("got %v, want the aggregate background pixel budget error", err)
			}
		})
	}
}
