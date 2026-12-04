package captcha

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ParsePHPConfig imports json_encode(config('captcha')) from mews/captcha.
// It accepts disable, characters, fontsDirectory, bgsDirectory, and named
// profiles. Each profile starts from [Defaults], and "default" is required.
// Profile settings include length, width, height, quality, math, sensitive,
// expire (positive seconds), characters, fonts, backgrounds, lines, lineWidth,
// lineColor, angle, contrast, sharpen, blur, invert, bgImage, bgColor,
// fontColors, textLeftPadding, and marginTop. Relative asset paths use the
// working directory.
//
// The importer ignores the top-level driver, the profile encrypt setting,
// and other unknown profile settings. It rejects profile-level fontsDirectory
// and bgsDirectory, nonpositive or overflowing expiry values, and invalid
// profiles or values. To use a profile without a deadline, set its Expire to
// [NoDeadline] in Go.
func ParsePHPConfig(data []byte) (Config, error) {
	var settings map[string]json.RawMessage
	if err := decodePHPValue(data, &settings); err != nil {
		return Config{}, fmt.Errorf("captcha: PHP config: %w", err)
	}

	cfg := defaultConfig()
	cfg.Profiles = make(map[string]Profile)
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		raw := settings[name]
		var err error
		switch name {
		case "driver":
			// Go uses its own drawing pipeline.
		case "disable":
			err = decodePHPValue(raw, &cfg.Disable)
		case "characters":
			cfg.Characters, err = parsePHPCharacters(raw)
		case "fontsDirectory":
			cfg.Fonts, err = parsePHPDirectory(raw)
		case "bgsDirectory":
			cfg.Backgrounds, err = parsePHPDirectory(raw)
		default:
			cfg.Profiles[name], err = parsePHPProfile(raw)
		}
		if err != nil {
			return Config{}, fmt.Errorf("captcha: PHP config %q: %w", name, err)
		}
	}
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func parsePHPProfile(data json.RawMessage) (Profile, error) {
	p := Defaults()
	// json_encode writes an empty PHP array as [].
	if bytes.Equal(bytes.TrimSpace(data), []byte("[]")) {
		return p, nil
	}
	var settings map[string]json.RawMessage
	if err := decodePHPValue(data, &settings); err != nil {
		return Profile{}, err
	}

	fields := map[string]any{
		"length": &p.Length, "width": &p.Width, "height": &p.Height,
		"quality": &p.Quality, "math": &p.Math, "sensitive": &p.Sensitive,
		"lines": &p.Lines, "lineWidth": &p.LineWidth, "lineColor": &p.LineColor,
		"angle": &p.Angle, "contrast": &p.Contrast, "sharpen": &p.Sharpen,
		"blur": &p.Blur, "invert": &p.Invert, "bgImage": &p.BgImage,
		"bgColor": &p.BgColor, "fontColors": &p.FontColors,
		"textLeftPadding": &p.TextLeftPadding, "marginTop": &p.MarginTop,
	}
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		raw := settings[name]
		var err error
		switch name {
		case "characters":
			p.Characters, err = parsePHPCharacters(raw)
		case "expire":
			p.Expire, err = parsePHPExpire(raw)
		case "fonts":
			p.Fonts, err = parsePHPAssets(raw)
		case "backgrounds":
			p.Backgrounds, err = parsePHPAssets(raw)
		case "fontsDirectory":
			err = errors.New("set fontsDirectory at the top level, or use a fonts list in the profile")
		case "bgsDirectory":
			err = errors.New("set bgsDirectory at the top level, or use a backgrounds list in the profile")
		default:
			if field, ok := fields[name]; ok {
				err = decodePHPValue(raw, field)
			}
		}
		if err != nil {
			return Profile{}, fmt.Errorf("%s: %w", name, err)
		}
	}

	return p, nil
}

func decodePHPValue(data json.RawMessage, into any) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("unexpected null")
	}
	return json.Unmarshal(data, into)
}

func parsePHPCharacters(raw json.RawMessage) ([]string, error) {
	var text string
	if decodePHPValue(raw, &text) == nil {
		return strings.Split(text, ""), nil
	}
	var entries []json.RawMessage
	if err := decodePHPValue(raw, &entries); err != nil {
		return nil, err
	}
	chars := make([]string, len(entries))
	for i, entry := range entries {
		if decodePHPValue(entry, &chars[i]) == nil {
			continue
		}
		var number int64
		if decodePHPValue(entry, &number) != nil {
			return nil, fmt.Errorf("character %d must be a string or integer", i)
		}
		chars[i] = strconv.FormatInt(number, 10)
	}

	return chars, nil
}

func parsePHPExpire(raw json.RawMessage) (time.Duration, error) {
	var seconds int64
	if err := decodePHPValue(raw, &seconds); err != nil {
		return 0, err
	}
	if seconds <= 0 {
		return 0, errors.New("expire must be positive; set Expire = captcha.NoDeadline in Go for a profile without a deadline")
	}
	if seconds > math.MaxInt64/int64(time.Second) {
		return 0, errors.New("expire is outside the supported range in seconds")
	}

	return time.Duration(seconds) * time.Second, nil
}

func parsePHPDirectory(raw json.RawMessage) ([]string, error) {
	var directory string
	if err := decodePHPValue(raw, &directory); err != nil {
		return nil, err
	}
	mapped, err := mapPHPAsset(directory)
	if err != nil {
		return nil, err
	}

	return []string{mapped}, nil
}

func parsePHPAssets(raw json.RawMessage) ([]string, error) {
	var entries []json.RawMessage
	if err := decodePHPValue(raw, &entries); err != nil {
		return nil, err
	}
	paths := make([]string, len(entries))
	for i, entry := range entries {
		var name string
		if err := decodePHPValue(entry, &name); err != nil {
			return nil, fmt.Errorf("path %d: %w", i, err)
		}
		mapped, err := mapPHPAsset(name)
		if err != nil {
			return nil, err
		}
		paths[i] = mapped
	}

	return paths, nil
}

func mapPHPAsset(name string) (string, error) {
	normalized := path.Clean(strings.ReplaceAll(name, "\\", "/"))
	if _, bundled, ok := strings.Cut("/"+strings.TrimPrefix(normalized, "/"), "/vendor/mews/captcha/assets/"); ok {
		return "{assets}/" + bundled, nil
	}
	if _, err := os.Stat(name); err != nil {
		return "", fmt.Errorf("asset path %q: %w", name, err)
	}

	return name, nil
}
