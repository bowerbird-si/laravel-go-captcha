package captcha

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bowerbird-si/laravel-go-captcha/draw"
	"github.com/bowerbird-si/laravel-go-captcha/internal/challenge"
)

// Unlimited is the attempt limit of a profile whose challenges may be retried
// until they are answered correctly. The failure limit still applies.
const Unlimited = challenge.Unlimited

// NoDeadline is the Expire of a profile whose challenges have no deadline of
// their own: they live for Config.NoDeadlineLifetime.
const NoDeadline time.Duration = 0

// Profile is one captcha style, like PHP's named arrays in config/captcha.php.
// Start every profile from [Defaults], so a Go zero value never means "unset".
type Profile struct {
	// Length is the number of characters, from 1 to 32.
	Length int
	// Width and Height are the image size in pixels: width 1 to 1000,
	// height 16 to 400. Each drawn entry needs at least eight pixels of
	// horizontal space after subtracting TextLeftPadding.
	Width, Height int
	// Quality is the JPEG quality, from 1 to 100. PHP ignores it; we don't.
	Quality int
	// Math draws "x + y = " and expects the sum.
	Math bool
	// Expire is how long a challenge may be answered, or NoDeadline.
	Expire time.Duration
	// Attempts is how many answers a challenge accepts, or Unlimited.
	Attempts int
	// Sensitive keeps the case of answers.
	Sensitive bool
	// Characters, when set, replaces Config.Characters for this profile.
	Characters []string
	// Lines is the number of extra noise lines: PHP draws Lines + 1.
	Lines int
	// LineWidth and LineColor style the noise lines.
	LineWidth int
	LineColor string
	// Angle is the largest rotation of a character, in degrees.
	Angle int
	// Contrast, Sharpen, Blur and Invert are filters, as in PHP.
	Contrast int
	Sharpen  int
	Blur     int
	Invert   bool
	// BgImage draws on a random background; otherwise on BgColor.
	BgImage bool
	BgColor string
	// FontColors, when set, is the palette for characters; otherwise each
	// character gets a random colour.
	FontColors []string
	// Fonts and Backgrounds replace PHP's enumerated asset lists per profile.
	// Nil inherits the corresponding Config list.
	Fonts, Backgrounds []string
	// TextLeftPadding and MarginTop place the characters; MarginTop 0 means
	// Height / Length.
	TextLeftPadding int
	MarginTop       int
}

// Defaults returns the PHP class defaults that every profile starts from.
// Like PHP, a named profile does not inherit from the "default" profile.
func Defaults() Profile {
	return Profile{
		Length:          5,
		Width:           120,
		Height:          36,
		Quality:         90,
		Expire:          60 * time.Second,
		Attempts:        1,
		Lines:           3,
		LineWidth:       2,
		LineColor:       "ff00ff",
		Angle:           15,
		BgImage:         true,
		BgColor:         "#ffffff",
		TextLeftPadding: 4,
	}
}

// PHPProfiles returns the five profiles that mews/captcha ships, as shipped.
// The "math" profile is a nine-character captcha: PHP never turns Math on
// for it.
func PHPProfiles() map[string]Profile {
	def := Defaults()
	def.Length, def.Width, def.Height, def.Quality = 6, 345, 65, 90

	flat := Defaults()
	flat.Length, flat.Width, flat.Height, flat.Quality = 6, 345, 65, 100
	flat.FontColors = []string{"#2c3e50", "#c0392b", "#16a085", "#c0392b", "#8e44ad", "#303f9f", "#f57c00", "#795548"}
	flat.Lines, flat.BgImage, flat.BgColor, flat.Contrast = 6, true, "#28faef", 0

	mini := Defaults()
	mini.Length, mini.Width, mini.Height = 3, 60, 32

	inverse := Defaults()
	inverse.Length, inverse.Width, inverse.Height, inverse.Quality = 5, 120, 36, 90
	inverse.Sensitive, inverse.Angle, inverse.Sharpen, inverse.Blur, inverse.Invert, inverse.Contrast = true, 12, 10, 2, false, -5

	math := Defaults()
	math.Length, math.Width, math.Height, math.Quality = 9, 120, 36, 90

	return map[string]Profile{"default": def, "flat": flat, "mini": mini, "inverse": inverse, "math": math}
}

// PHPCharacters is the alphabet mews/captcha ships.
func PHPCharacters() []string {
	var chars []string
	for c := 'A'; c <= 'Z'; c++ {
		chars = append(chars, string(c))
	}
	for c := 'a'; c <= 'z'; c++ {
		chars = append(chars, string(c))
	}
	for c := '0'; c <= '9'; c++ {
		chars = append(chars, string(c))
	}

	return chars
}

// Config is the package's settings. [New]'s configure functions change it
// after the package reads the environment.
type Config struct {
	// Disable turns the captcha off: no routes, and rules pass unless they
	// opt into FailClosedWhenDisabled.
	// Issue returns an error, Image returns HTTP 404, and the direct checks
	// return false. Src and Img still generate URLs and markup. CAPTCHA_DISABLE
	// sets it.
	Disable bool
	// Characters is the default alphabet. Each entry is one drawn character
	// (it may be several runes).
	Characters []string
	// Profiles are the named captcha styles; "default" must exist.
	Profiles map[string]Profile
	// Fonts and Backgrounds replace PHP's fontsDirectory and bgsDirectory.
	// Each path may name a file or directory. Nil selects bundled assets.
	Fonts, Backgrounds []string
	// AssetFS supplies PHP's asset paths from a filesystem such as embed.FS.
	// Nil reads local paths. "{assets}/" always refers to bundled assets.
	AssetFS fs.FS
	// RenderConcurrency caps simultaneous calls to PHP's Captcha::create
	// equivalent. Zero uses GOMAXPROCS.
	RenderConcurrency int
	// Renderer supplies a custom implementation of PHP's image renderer.
	// Nil selects the bundled drawing pipeline.
	Renderer Renderer
	// Store names the cache store for challenges and failure quotas, or ""
	// for the application's default. CAPTCHA_STORE sets it. It must be
	// shared between processes.
	Store string
	// SingleProcess allows a process-local store (memory), for an application
	// that runs exactly one process. CAPTCHA_SINGLE_PROCESS sets it.
	SingleProcess bool
	// TrustStore confirms the resolved cache store is shared between processes
	// and supports atomic compare-and-swap and counters. In production, a
	// database cache configured with SQLite also requires it to confirm the
	// resolved store uses a separate database file.
	TrustStore bool
	// Throttle is how many challenges a client may get per minute, on every
	// entry point; 0 turns it off. CAPTCHA_THROTTLE sets it.
	Throttle int
	// Failures caps wrong answers per client and profile in a fixed minute.
	// Checks reserve one unit in advance. Zero turns the limit off.
	// CAPTCHA_FAILURES sets it.
	Failures int
	// NoDeadlineLifetime is how long a challenge of a NoDeadline profile
	// lives.
	NoDeadlineLifetime time.Duration
	// Field and KeyField are the form fields of the answer and the keyed
	// challenge id. They are never flashed as old input.
	Field, KeyField string
}

// defaultConfig is the configuration before the environment and the
// application's changes.
func defaultConfig() Config {
	return Config{
		Characters:         PHPCharacters(),
		Profiles:           PHPProfiles(),
		Throttle:           30,
		Failures:           10,
		NoDeadlineLifetime: 24 * time.Hour,
		Field:              "captcha",
		KeyField:           "captcha_key",
	}
}

// validate checks the settings against the limits shared with
// laravel-rust-captcha.
func (c Config) validate() error {
	var errs []error
	if _, ok := c.Profiles["default"]; !ok {
		errs = append(errs, errors.New(`captcha: the "default" profile is missing`))
	}
	alphabetErr := checkCharacters("global Characters", c.Characters)
	if alphabetErr != nil {
		errs = append(errs, alphabetErr)
	}
	if c.NoDeadlineLifetime <= 0 {
		errs = append(errs, errors.New("captcha: NoDeadlineLifetime must be positive"))
	}
	if c.Throttle < 0 || c.Failures < 0 {
		errs = append(errs, errors.New("captcha: Throttle and Failures can't be negative"))
	}
	if c.Field == "" || c.KeyField == "" || c.Field == c.KeyField {
		errs = append(errs, errors.New("captcha: Field and KeyField must be set and differ"))
	}
	if c.RenderConcurrency < 0 {
		errs = append(errs, errors.New("captcha: RenderConcurrency can't be negative"))
	}
	for _, name := range slices.Sorted(maps.Keys(c.Profiles)) {
		p := c.Profiles[name]
		if err := p.validate(name); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := p.validateSpacing(); err != nil {
			errs = append(errs, fmt.Errorf("captcha: profile %q: %w", name, err))
		}
		if !p.Math && (p.Characters != nil || alphabetErr == nil) {
			longest := 0
			for _, entry := range p.alphabet(c.Characters) {
				longest = max(longest, len(drawnEntry(entry, p.Sensitive)))
			}
			if p.Length*longest > challenge.MaxAnswerBytes {
				errs = append(errs, fmt.Errorf("captcha: profile %q: Length × longest normalized entry is %d bytes; the answer must fit within %d bytes", name, p.Length*longest, challenge.MaxAnswerBytes))
			}
		}
	}

	return errors.Join(errs...)
}

func (p Profile) validate(name string) error {
	if !validProfileName(name) {
		return fmt.Errorf("captcha: profile name %q: use letters, digits, '-' and '_', and not \"api\"", name)
	}
	var errs []error
	if err := p.drawing().Validate(); err != nil {
		errs = append(errs, fmt.Errorf("captcha: profile %q: %w", name, err))
	}
	if p.Attempts < 0 {
		errs = append(errs, fmt.Errorf("captcha: profile %q: Attempts can't be negative", name))
	}
	if p.Math && (p.Attempts == Unlimited || p.Attempts > 3) {
		errs = append(errs, fmt.Errorf("captcha: profile %q: Math requires 1 to 3 attempts", name))
	}
	if p.Expire < 0 {
		errs = append(errs, fmt.Errorf("captcha: profile %q: Expire can't be negative", name))
	}
	if p.Characters != nil {
		if err := checkCharacters(fmt.Sprintf("profile %q: Characters", name), p.Characters); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

func checkCharacters(what string, chars []string) error {
	if len(chars) < 1 || len(chars) > 256 {
		return fmt.Errorf("captcha: %s has %d entries; it needs 1 to 256", what, len(chars))
	}
	for _, c := range chars {
		if !utf8.ValidString(c) || strings.TrimSpace(c) == "" {
			return fmt.Errorf("captcha: %s has an empty, whitespace-only or invalid entry", what)
		}
		if len(c) > challenge.MaxAnswerBytes {
			return fmt.Errorf("captcha: %s entry is %d bytes; each entry must fit within %d bytes", what, len(c), challenge.MaxAnswerBytes)
		}
		if strings.ContainsRune(c, utf8.RuneError) {
			return fmt.Errorf("captcha: %s contains the Unicode replacement character (U+FFFD)", what)
		}
	}

	return nil
}

func validProfileName(name string) bool {
	if len(name) == 0 || len(name) > 64 || name == "api" {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}

	return true
}

func (p Profile) alphabet(global []string) []string {
	if p.Characters != nil {
		return p.Characters
	}
	return global
}

func (p Profile) validateSpacing() error {
	// Leave at least eight pixels between anchors. PHP's proportional glyphs
	// can still overlap, especially when an entry contains several runes.
	const minStep = 8
	count := p.Length
	if p.Math {
		count = len("10 + 1 = ")
	}
	if p.TextLeftPadding < 0 || p.Width-p.TextLeftPadding < minStep*count {
		return fmt.Errorf("image Width must leave at least %d pixels per drawn entry: (Width - TextLeftPadding) / %d, with nonnegative TextLeftPadding", minStep, count)
	}
	return nil
}

func (c Config) drawingProfile(p Profile) draw.Profile {
	drawing := p.drawing()
	if p.Math {
		drawing.Entries = strings.Split("0123456789 +=", "")
	} else {
		entries := p.alphabet(c.Characters)
		drawing.Entries = make([]string, len(entries))
		for i, entry := range entries {
			drawing.Entries[i] = drawnEntry(entry, p.Sensitive)
		}
	}
	return drawing
}

func (c Config) renderLimit() int {
	if c.RenderConcurrency == 0 {
		return runtime.GOMAXPROCS(0)
	}
	return c.RenderConcurrency
}
