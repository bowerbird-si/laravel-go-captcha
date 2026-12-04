package draw

import (
	"bytes"
	"encoding/binary"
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
