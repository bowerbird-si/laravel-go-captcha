package draw

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"maps"
	"math/rand/v2"
	"slices"

	"golang.org/x/image/font/sfnt"
)

// Renderer draws PHP's Captcha::create image for a profile, text and noise seed.
type Renderer interface {
	Render(profile string, text []string, seed [32]byte) ([]byte, error)
}

type renderer map[string]style

type style struct {
	Profile
	base, line  color.NRGBA
	palette     []color.NRGBA
	fonts       []*sfnt.Font
	entryFonts  map[string][]*sfnt.Font
	backgrounds []*image.RGBA
}

// New prepares PHP's captcha styles and loads their assets. The returned
// renderer can be shared by concurrent callers.
func New(profiles map[string]Profile, sources Assets) (Renderer, error) {
	loader, err := newLoader(sources)
	if err != nil {
		return nil, err
	}
	out := make(renderer, len(profiles))
	for _, name := range slices.Sorted(maps.Keys(profiles)) {
		s, err := prepare(profiles[name], loader)
		if err != nil {
			return nil, fmt.Errorf("profile %q: %w", name, err)
		}
		out[name] = s
	}

	return out, nil
}

func prepare(p Profile, loader *assetLoader) (style, error) {
	s := style{Profile: p}
	if err := p.Validate(); err != nil {
		return s, err
	}
	var err error
	if s.base, err = ParseColor(p.BgColor); err != nil {
		return s, fmt.Errorf("BgColor: %w", err)
	}
	if s.line, err = ParseColor(p.LineColor); err != nil {
		return s, fmt.Errorf("LineColor: %w", err)
	}
	for _, value := range p.FontColors {
		c, err := ParseColor(value)
		if err != nil {
			return s, fmt.Errorf("FontColors: %w", err)
		}
		s.palette = append(s.palette, c)
	}
	if s.fonts, err = loader.fontSet(p.Fonts); err != nil {
		return s, fmt.Errorf("fonts: %w", err)
	}
	if len(p.Entries) != 0 {
		s.entryFonts = make(map[string][]*sfnt.Font, len(p.Entries))
		for _, entry := range p.Entries {
			if _, ok := s.entryFonts[entry]; ok {
				continue
			}
			fonts := fontsForEntry(s.fonts, entry)
			if len(fonts) == 0 {
				return s, fmt.Errorf("no font can draw every character in entry %q", entry)
			}
			s.entryFonts[entry] = fonts
		}
	}
	if s.backgrounds, err = loader.backgroundSet(p.Backgrounds, image.Pt(p.Width, p.Height)); err != nil {
		return s, fmt.Errorf("backgrounds: %w", err)
	}

	return s, nil
}

func (r renderer) Render(profile string, text []string, seed [32]byte) ([]byte, error) {
	s, ok := r[profile]
	if !ok {
		return nil, fmt.Errorf("unknown drawing profile %q", profile)
	}
	random := rand.New(rand.NewChaCha8(seed))
	img := image.NewRGBA(image.Rect(0, 0, s.Width, s.Height))
	// JPEG has no alpha. Composite the fill or background onto an opaque white canvas, as GD does.
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	if s.BgImage {
		bg := s.backgrounds[random.IntN(len(s.backgrounds))]
		draw.Draw(img, img.Bounds(), bg, image.Point{}, draw.Over)
	} else {
		draw.Draw(img, img.Bounds(), image.NewUniform(s.base), image.Point{}, draw.Over)
	}

	// Intervention reverses its public contrast setting before passing it to GD.
	contrast(img, -s.Contrast)
	if err := s.drawText(img, text, random); err != nil {
		return nil, err
	}
	for i := 0; i <= s.Lines; i++ {
		x0 := random.IntN(s.Width+1) + i*random.IntN(s.Height+1)
		y0 := random.IntN(s.Height + 1)
		x1 := random.IntN(s.Width + 1)
		y1 := random.IntN(s.Height + 1)
		stroke(img, x0, y0, x1, y1, s.LineWidth, s.line)
	}
	if s.Sharpen > 0 {
		sharpen(img, s.Sharpen)
	}
	if s.Invert {
		invert(img)
	}
	for range s.Blur {
		blur(img)
	}

	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: s.Quality}); err != nil {
		return nil, err
	}

	return out.Bytes(), nil
}
