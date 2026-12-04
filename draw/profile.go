// Package draw implements the mews/captcha image pipeline without Laravel.
package draw

import (
	"errors"
	"fmt"
)

// Profile contains the drawing fields from PHP's config/captcha.php profiles.
type Profile struct {
	// Width, Height and Length correspond to PHP's width, height and length.
	Width, Height, Length int
	// Quality is PHP's quality setting, applied to JPEG encoding.
	Quality int
	// TextLeftPadding and MarginTop correspond to PHP's textLeftPadding and marginTop.
	TextLeftPadding, MarginTop int
	// Angle, Lines and LineWidth correspond to PHP's angle, lines and lineWidth.
	Angle, Lines, LineWidth int
	// Contrast, Sharpen, Blur and Invert apply PHP's corresponding filters.
	Contrast, Sharpen, Blur int
	Invert                  bool
	// BgImage and BgColor correspond to PHP's bgImage and bgColor.
	BgImage bool
	BgColor string
	// LineColor corresponds to PHP's lineColor.
	LineColor string
	// FontColors corresponds to PHP's fontColors palette.
	FontColors []string
	// Fonts and Backgrounds replace PHP's enumerated fonts and backgrounds.
	Fonts, Backgrounds []string
	// Entries lists the text entries this profile can draw, as in PHP's
	// characters array. If supplied, New checks that each entry has a font.
	Entries []string
}

// Validate checks the supported bounds of PHP's drawing settings.
func (p Profile) Validate() error {
	var errs []error
	for _, bound := range []struct {
		name      string
		v, lo, hi int
	}{
		{"Width", p.Width, 1, 1000}, {"Height", p.Height, 16, 400}, {"Length", p.Length, 1, 32},
		{"Quality", p.Quality, 1, 100}, {"Lines", p.Lines, 0, 100}, {"LineWidth", p.LineWidth, 1, 20},
		{"Angle", p.Angle, 0, 180}, {"Contrast", p.Contrast, -100, 100},
		{"Sharpen", p.Sharpen, 0, 100}, {"Blur", p.Blur, 0, 10},
	} {
		if bound.v < bound.lo || bound.v > bound.hi {
			errs = append(errs, fmt.Errorf("%s is %d; it must be from %d to %d", bound.name, bound.v, bound.lo, bound.hi))
		}
	}

	return errors.Join(errs...)
}

// Layout returns the left positions and common top used by PHP's Captcha::text.
// Spacing uses the drawn character count so math expressions fit when it differs from Length.
func Layout(p Profile, textLength int) (lefts []int, top int) {
	top = p.MarginTop
	if top == 0 && p.Length > 0 {
		top = p.Height / p.Length
	}
	lefts = make([]int, textLength)
	for i := range lefts {
		padding := float64(p.TextLeftPadding)
		lefts[i] = int(padding + float64(i)*(float64(p.Width)-padding)/float64(textLength))
	}

	return lefts, top
}
