package captcha

import (
	"slices"
	"strings"
	"testing"
)

func TestProfileLimits(t *testing.T) {
	p := Defaults()
	for _, bound := range []struct {
		name      string
		field     *int
		low, high int
	}{
		{"Width", &p.Width, 1, 1000}, {"Height", &p.Height, 16, 400}, {"Length", &p.Length, 1, 32},
		{"Lines", &p.Lines, 0, 100}, {"LineWidth", &p.LineWidth, 1, 20}, {"Angle", &p.Angle, 0, 180},
		{"Contrast", &p.Contrast, -100, 100}, {"Sharpen", &p.Sharpen, 0, 100}, {"Blur", &p.Blur, 0, 10},
		{"Quality", &p.Quality, 1, 100},
	} {
		t.Run(bound.name, func(t *testing.T) {
			old := *bound.field
			defer func() { *bound.field = old }()
			for _, value := range []int{bound.low - 1, bound.high + 1} {
				*bound.field = value
				if err := p.validate("default"); err == nil || !strings.Contains(err.Error(), bound.name) {
					t.Errorf("value %d: want error about %s, got %v", value, bound.name, err)
				}
			}
			for _, value := range []int{bound.low, bound.high} {
				*bound.field = value
				if err := p.validate("default"); err != nil {
					t.Errorf("value %d: %v", value, err)
				}
			}
		})
	}
	if err := p.validate("api"); err == nil {
		t.Error("accepted a profile named api")
	}
}

func TestAlphabetLimits(t *testing.T) {
	for _, size := range []int{0, 1, 256, 257} {
		characters := slices.Repeat([]string{"é"}, size)
		cfg := defaultConfig()
		cfg.Characters = characters
		valid := size >= 1 && size <= 256
		if err := cfg.validate(); (err == nil) != valid {
			t.Errorf("global alphabet with %d entries: %v", size, err)
		}
		p := Defaults()
		p.Characters = characters
		if err := p.validate("default"); (err == nil) != valid {
			t.Errorf("profile alphabet with %d entries: %v", size, err)
		}
	}
}

func TestAlphabetRejectsReplacementCharacter(t *testing.T) {
	cfg := defaultConfig()
	cfg.Characters = []string{"a\uFFFD"}
	profile := cfg.Profiles["mini"]
	profile.Characters = []string{"\uFFFDb"}
	cfg.Profiles["mini"] = profile

	err := cfg.validate()
	if err == nil ||
		!strings.Contains(err.Error(), "global Characters contains the Unicode replacement character (U+FFFD)") ||
		!strings.Contains(err.Error(), `profile "mini": Characters contains the Unicode replacement character (U+FFFD)`) {
		t.Fatalf("want replacement character errors for the global and mini alphabets, got %v", err)
	}
}
