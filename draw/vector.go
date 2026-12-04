package draw

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

func (s style) drawText(img *image.RGBA, text []string, random *rand.Rand) error {
	lefts, top := Layout(s.Profile, len(text))
	var glyphs sfnt.Buffer
	var raster vector.Rasterizer
	for i, entry := range text {
		fonts := s.entryFonts[entry]
		if fonts == nil {
			fonts = s.fonts
		}
		f := fonts[random.IntN(len(fonts))]
		size := s.Height - random.IntN(11)
		var ink color.NRGBA
		if len(s.palette) > 0 {
			ink = s.palette[random.IntN(len(s.palette))]
		} else {
			rgb := random.Uint32N(1 << 24)
			ink = color.NRGBA{R: uint8(rgb >> 16), G: uint8(rgb >> 8), B: uint8(rgb), A: 255}
		}
		angle := float64(random.IntN(2*s.Angle+1) - s.Angle)
		if err := drawGlyph(img, &raster, f, &glyphs, entry, size, lefts[i], top, angle, ink); err != nil {
			return fmt.Errorf("captcha glyph: %w", err)
		}
	}

	return nil
}

// Fonts are picked per entry, so a candidate must support all its runes.
func fontsForEntry(fonts []*sfnt.Font, entry string) []*sfnt.Font {
	var buf sfnt.Buffer
	var matching []*sfnt.Font
nextFont:
	for _, f := range fonts {
		for _, ch := range entry {
			index, err := f.GlyphIndex(&buf, ch)
			if err != nil || index == 0 {
				continue nextFont
			}
			outline, err := f.LoadGlyph(&buf, index, fixed.I(16), nil)
			if err != nil || (len(outline) == 0 && !unicode.IsSpace(ch)) {
				continue nextFont
			}
		}
		matching = append(matching, f)
	}
	return matching
}

func drawGlyph(img *image.RGBA, raster *vector.Rasterizer, f *sfnt.Font, buf *sfnt.Buffer, entry string, size, left, top int, angle float64, ink color.NRGBA) error {
	// Intervention converts the configured pixel size to points with a
	// factor of 0.76. GD renders those points at 96 pixels per inch.
	ppem := fixed.Int26_6(math.Round(float64(size) * 0.76 * 96 / 72 * 64))
	outline, err := textOutline(f, buf, entry, ppem)
	if err != nil || len(outline) == 0 {
		return err
	}

	// Intervention aligns the block by the height of the capital T and
	// preserves each glyph's bearings relative to the baseline.
	index, err := f.GlyphIndex(buf, 'T')
	if err != nil {
		return err
	}
	bounds, _, err := f.GlyphBounds(buf, index, ppem, font.HintingNone)
	if err != nil {
		return err
	}
	capHeight := int(bounds.Max.Y)/64 - int(bounds.Min.Y)/64
	paintText(img, raster, outline, left, top, capHeight, angle*math.Pi/180, ink)
	return nil
}

// textOutline combines all runes in one alphabet entry with the same font and
// rotation. The segments from LoadGlyph are valid only until the next call.
func textOutline(f *sfnt.Font, buf *sfnt.Buffer, entry string, size fixed.Int26_6) (sfnt.Segments, error) {
	var outline sfnt.Segments
	var advance fixed.Int26_6
	var previous sfnt.GlyphIndex
	for i, ch := range entry {
		index, err := f.GlyphIndex(buf, ch)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			kern, err := f.Kern(buf, previous, index, size, font.HintingNone)
			if err != nil && err != sfnt.ErrNotFound {
				return nil, err
			}
			advance += kern
		}
		segments, err := f.LoadGlyph(buf, index, size, nil)
		if err != nil {
			return nil, err
		}
		for _, segment := range segments {
			for j := range segment.Args {
				segment.Args[j].X += advance
			}
			outline = append(outline, segment)
		}
		dx, err := f.GlyphAdvance(buf, index, size, font.HintingNone)
		if err != nil {
			return nil, err
		}
		advance += dx
		previous = index
	}

	return outline, nil
}

func paintText(img *image.RGBA, raster *vector.Rasterizer, segments sfnt.Segments, left, top, capHeight int, angle float64, ink color.NRGBA) {
	sin, cos := math.Sincos(angle)
	// Rotate the baseline around the top-left anchor, then snap it to the
	// integer position passed to imagettftext.
	baselineX := int(float64(left) - float64(capHeight)*math.Round(sin*1e6)/1e6)
	baselineY := int(float64(top) + float64(capHeight)*math.Round(cos*1e6)/1e6)
	transform := func(p fixed.Point26_6) (x, y float64) {
		x = float64(p.X) / 64
		y = float64(p.Y) / 64
		return float64(baselineX) + x*cos - y*sin, float64(baselineY) + x*sin + y*cos
	}
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, segment := range segments {
		for _, p := range segment.Args[:coordinateCount(segment.Op)] {
			x, y := transform(p)
			minX, minY = min(minX, x), min(minY, y)
			maxX, maxY = max(maxX, x), max(maxY, y)
		}
	}
	rect := clip(img.Bounds(), minX, minY, maxX, maxY)
	if rect.Empty() {
		return
	}
	raster.Reset(rect.Dx(), rect.Dy())
	at := func(p fixed.Point26_6) (float32, float32) {
		x, y := transform(p)
		return float32(x - float64(rect.Min.X)), float32(y - float64(rect.Min.Y))
	}
	for _, segment := range segments {
		x, y := at(segment.Args[0])
		switch segment.Op {
		case sfnt.SegmentOpMoveTo:
			raster.MoveTo(x, y)
		case sfnt.SegmentOpLineTo:
			raster.LineTo(x, y)
		case sfnt.SegmentOpQuadTo:
			x1, y1 := at(segment.Args[1])
			raster.QuadTo(x, y, x1, y1)
		case sfnt.SegmentOpCubeTo:
			x1, y1 := at(segment.Args[1])
			x2, y2 := at(segment.Args[2])
			raster.CubeTo(x, y, x1, y1, x2, y2)
		}
	}
	raster.Draw(img, rect, image.NewUniform(ink), image.Point{})
}

func coordinateCount(op sfnt.SegmentOp) int {
	switch op {
	case sfnt.SegmentOpQuadTo:
		return 2
	case sfnt.SegmentOpCubeTo:
		return 3
	default:
		return 1
	}
}

func clip(bounds image.Rectangle, minX, minY, maxX, maxY float64) image.Rectangle {
	minX, minY = max(minX, float64(bounds.Min.X)), max(minY, float64(bounds.Min.Y))
	maxX, maxY = min(maxX, float64(bounds.Max.X)), min(maxY, float64(bounds.Max.Y))
	if minX >= maxX || minY >= maxY {
		return image.Rectangle{}
	}

	return image.Rect(int(math.Floor(minX)), int(math.Floor(minY)), int(math.Ceil(maxX)), int(math.Ceil(maxY)))
}

func stroke(img *image.RGBA, fromX, fromY, toX, toY, width int, ink color.NRGBA) {
	x0, y0 := float64(fromX)+0.5, float64(fromY)+0.5
	x1, y1 := float64(toX)+0.5, float64(toY)+0.5
	dx, dy := x1-x0, y1-y0
	length := math.Hypot(dx, dy)
	if length == 0 {
		dx, dy, length = 1, 0, 1
	}
	dx, dy = dx/length, dy/length
	half := float64(width) / 2
	px, py := -dy*half, dx*half
	// Square caps include a pixel at each endpoint, even for a point stroke.
	cap := 0.5
	if x0 == x1 && y0 == y1 {
		cap = half
	}
	x0, y0 = x0-dx*cap, y0-dy*cap
	x1, y1 = x1+dx*cap, y1+dy*cap
	rect := clip(img.Bounds(), min(x0, x1)-math.Abs(px), min(y0, y1)-math.Abs(py),
		max(x0, x1)+math.Abs(px), max(y0, y1)+math.Abs(py))
	if rect.Empty() {
		return
	}
	x0, x1 = x0-float64(rect.Min.X), x1-float64(rect.Min.X)
	y0, y1 = y0-float64(rect.Min.Y), y1-float64(rect.Min.Y)
	raster := vector.NewRasterizer(rect.Dx(), rect.Dy())
	raster.MoveTo(float32(x0+px), float32(y0+py))
	raster.LineTo(float32(x1+px), float32(y1+py))
	raster.LineTo(float32(x1-px), float32(y1-py))
	raster.LineTo(float32(x0-px), float32(y0-py))
	raster.ClosePath()
	raster.Draw(img, rect, image.NewUniform(ink), image.Point{})
}
