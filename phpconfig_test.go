package captcha

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParsePHPConfigFixtures(t *testing.T) {
	for _, name := range []string{"upstream", "example-app"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile("testdata/conformance/php_configs/" + name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := ParsePHPConfig(data)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(cfg.Fonts, []string{"{assets}/fonts"}) ||
				!reflect.DeepEqual(cfg.Backgrounds, []string{"{assets}/backgrounds"}) {
				t.Errorf("asset paths: fonts %v, backgrounds %v", cfg.Fonts, cfg.Backgrounds)
			}
			if name == "upstream" {
				if !reflect.DeepEqual(cfg.Profiles, PHPProfiles()) {
					t.Errorf("profiles differ from PHPProfiles(): %+v", cfg.Profiles)
				}
				if !reflect.DeepEqual(cfg.Characters, PHPCharacters()) {
					t.Errorf("characters = %v, want PHPCharacters()", cfg.Characters)
				}
				return
			}
			contact, ok := cfg.Profiles["contact"]
			if !ok || contact.Length != 5 || contact.Width != 180 || contact.Expire != 120*time.Second || contact.Quality != 95 {
				t.Errorf("unexpected contact profile: %+v", contact)
			}
			if len(cfg.Profiles) != 2 || strings.Join(cfg.Characters, "") != "ABCDEFGHJKMNPQRSTUWXYZ23456789" {
				t.Errorf("unexpected profiles or characters: %+v", cfg)
			}
		})
	}
}

func TestParsePHPConfigOverrides(t *testing.T) {
	directory := t.TempDir()
	data, err := json.Marshal(map[string]any{
		"characters":     "Aé7",
		"fontsDirectory": directory,
		"default": map[string]any{
			"bgImage": false, "lines": 0, "angle": 0, "expire": 45, "encrypt": true,
			"characters":  []any{"xy", 7, -15},
			"fonts":       []string{`C:\app\vendor\mews\captcha\assets\fonts\Roboto_regular.ttf`},
			"backgrounds": []string{"/app/vendor/mews/captcha/assets/backgrounds/01.png", directory},
		},
		"contact": []any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := ParsePHPConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg.Characters, []string{"A", "é", "7"}) || !reflect.DeepEqual(cfg.Fonts, []string{directory}) {
		t.Errorf("unexpected config alphabet or fonts: %+v", cfg)
	}
	want := Defaults()
	want.BgImage, want.Lines, want.Angle, want.Expire = false, 0, 0, 45*time.Second
	want.Characters = []string{"xy", "7", "-15"}
	want.Fonts = []string{"{assets}/fonts/Roboto_regular.ttf"}
	want.Backgrounds = []string{"{assets}/backgrounds/01.png", directory}
	if got := cfg.Profiles["default"]; !reflect.DeepEqual(got, want) {
		t.Errorf("profile = %+v, want %+v", got, want)
	}
	if got := cfg.Profiles["contact"]; !reflect.DeepEqual(got, Defaults()) {
		t.Errorf("contact = %+v, want class defaults", got)
	}
}

func TestParsePHPConfigErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.ttf")
	raw, err := json.Marshal(missing)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ data, want string }{
		{`null`, "null"},
		{`{}`, "default"},
		{`{"default": null}`, "default"},
		{`{"default": {"fontsDirectory": "fonts"}}`, "use a fonts list"},
		{`{"default": {"bgsDirectory": "backgrounds"}}`, "use a backgrounds list"},
		{`{"default": {"characters": [true]}}`, "string or integer"},
		{`{"default": {"characters": [1.5]}}`, "string or integer"},
		{`{"default": {"expire": 9223372036854775807}}`, "expire"},
		{`{"default": {"expire": -1}}`, "expire"},
		{`{"default": {"length": 0}}`, "Length"},
		{`{"default": {"fonts": [` + string(raw) + `]}}`, missing},
		{`{"default": {}, "bgsDirectory": ` + string(raw) + `}`, missing},
	} {
		if _, err := ParsePHPConfig([]byte(tc.data)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("ParsePHPConfig(%s): got %v, want %q", tc.data, err, tc.want)
		}
	}
}

// FuzzParsePHPConfig checks that the PHP config importer only returns valid settings.
func FuzzParsePHPConfig(f *testing.F) {
	f.Fuzz(func(t *testing.T, data []byte) {
		cfg, err := ParsePHPConfig(data)
		if err == nil {
			if err := cfg.validate(); err != nil {
				t.Fatalf("imported invalid config: %v", err)
			}
		}
	})
}
