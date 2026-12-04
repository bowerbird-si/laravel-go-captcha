package captcha_test

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	captcha "github.com/bowerbird-si/laravel-go-captcha"
)

// phpProfile is one profile as the PHP fixtures export it.
type phpProfile struct {
	Length, Width, Height, Angle, Lines, LineWidth int
	LineColor                                      string
	Contrast, Quality, Sharpen, Blur               int
	BgImage                                        bool
	BgColor                                        string
	Invert, Sensitive, Math                        bool
	TextLeftPadding                                int
	Expire                                         int
	MarginTop                                      int
	FontColors, Fonts, Backgrounds                 []string
	Characters                                     []any
}

func readFixture(t *testing.T, name string, into any) {
	t.Helper()
	raw, err := os.ReadFile("testdata/conformance/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatal(err)
	}
}

func fromGo(p captcha.Profile, chars []string) phpProfile {
	if p.Characters != nil {
		chars = p.Characters
	}
	out := phpProfile{
		Length: p.Length, Width: p.Width, Height: p.Height, Angle: p.Angle, Lines: p.Lines, LineWidth: p.LineWidth,
		LineColor: p.LineColor, Contrast: p.Contrast, Quality: p.Quality, Sharpen: p.Sharpen, Blur: p.Blur,
		BgImage: p.BgImage, BgColor: p.BgColor, Invert: p.Invert, Sensitive: p.Sensitive, Math: p.Math,
		TextLeftPadding: p.TextLeftPadding, Expire: int(p.Expire / time.Second), MarginTop: p.MarginTop,
		FontColors: p.FontColors, Fonts: p.Fonts, Backgrounds: p.Backgrounds,
	}
	if out.FontColors == nil {
		out.FontColors = []string{}
	}
	for _, c := range chars {
		out.Characters = append(out.Characters, c)
	}

	return out
}

// normalize makes PHP's integer alphabet entries strings, the way they're drawn.
func normalize(p phpProfile) phpProfile {
	for i, c := range p.Characters {
		p.Characters[i] = fmt.Sprint(c)
	}

	return p
}

// The five shipped profiles match PHP's effective settings.
func TestShippedProfilesMatchPHP(t *testing.T) {
	var f struct {
		ClassDefaults phpProfile            `json:"class_defaults"`
		Profiles      map[string]phpProfile `json:"profiles"`
	}
	readFixture(t, "profiles.json", &f)
	// Go keeps the alphabet in Config and Defaults leaves the profile override nil.
	f.ClassDefaults.Characters = nil
	if got, want := fromGo(captcha.Defaults(), nil), normalize(f.ClassDefaults); !reflect.DeepEqual(got, want) {
		t.Errorf("class defaults:\n go  %+v\n php %+v", got, want)
	}
	got := captcha.PHPProfiles()
	if len(got) != len(f.Profiles) {
		t.Fatalf("%d profiles, PHP has %d", len(got), len(f.Profiles))
	}
	for name, want := range f.Profiles {
		g, ok := got[name]
		if !ok {
			t.Errorf("profile %q missing", name)

			continue
		}
		if a, b := normalize(fromGo(g, captcha.PHPCharacters())), normalize(want); !reflect.DeepEqual(a, b) {
			t.Errorf("profile %q:\n go  %+v\n php %+v", name, a, b)
		}
	}
}

// The runner understands fixtures format 1. A new format from the owner
// (laravel-rust-captcha) needs the runner updated before the copy.
func TestFixturesFormatVersion(t *testing.T) {
	var m struct {
		FormatVersion int `json:"format_version"`
	}
	readFixture(t, "manifest.json", &m)
	if m.FormatVersion != 1 {
		t.Fatalf("fixtures format_version is %d; this runner understands 1", m.FormatVersion)
	}
}
