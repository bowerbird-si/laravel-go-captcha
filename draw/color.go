package draw

import (
	"encoding/hex"
	"fmt"
	"image/color"
	"math"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/image/colornames"
)

var decimal = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)$`)

// ParseColor reads the hex, RGB, RGBA and named colours used by PHP's ImageManager.
func ParseColor(value string) (color.NRGBA, error) {
	s := strings.ToLower(strings.TrimSpace(value))
	if s == "transparent" {
		return color.NRGBA{}, nil
	}
	if s == "rebeccapurple" {
		return color.NRGBA{R: 102, G: 51, B: 153, A: 255}, nil
	}
	if c, ok := colornames.Map[s]; ok {
		return color.NRGBA(c), nil
	}
	if c, ok := parseHex(strings.TrimPrefix(s, "#")); ok {
		return c, nil
	}
	if c, ok := parseRGB(s); ok {
		return c, nil
	}

	return color.NRGBA{}, fmt.Errorf("invalid colour %q", value)
}

func parseHex(s string) (color.NRGBA, bool) {
	var rgba [4]byte
	rgba[3] = 255
	switch len(s) {
	case 3, 4:
		for i := range len(s) {
			n, err := strconv.ParseUint(s[i:i+1], 16, 4)
			if err != nil {
				return color.NRGBA{}, false
			}
			rgba[i] = byte(n * 17)
		}
	case 6, 8:
		if _, err := hex.Decode(rgba[:], []byte(s)); err != nil {
			return color.NRGBA{}, false
		}
	default:
		return color.NRGBA{}, false
	}
	return color.NRGBA{R: rgba[0], G: rgba[1], B: rgba[2], A: rgba[3]}, true
}

func parseRGB(s string) (color.NRGBA, bool) {
	name, args, ok := strings.Cut(s, "(")
	if !ok || (name != "rgb" && name != "rgba") || !strings.HasSuffix(args, ")") {
		return color.NRGBA{}, false
	}
	parts := rgbParts(strings.TrimSuffix(args, ")"))
	if len(parts) != 3 && len(parts) != 4 {
		return color.NRGBA{}, false
	}
	rgba := [4]uint8{0, 0, 0, 255}
	for i, part := range parts {
		part, percent := strings.CutSuffix(strings.TrimSpace(part), "%")
		limit := 255.0
		switch {
		case percent:
			limit = 100
		case i == 3:
			limit = 1
		}
		if !decimal.MatchString(part) {
			return color.NRGBA{}, false
		}
		n, err := strconv.ParseFloat(part, 64)
		if err != nil || n > limit {
			return color.NRGBA{}, false
		}
		rgba[i] = uint8(math.Round(n * 255 / limit))
	}

	return color.NRGBA{R: rgba[0], G: rgba[1], B: rgba[2], A: rgba[3]}, true
}

func rgbParts(args string) []string {
	if strings.Contains(args, ",") {
		return strings.SplitN(args, ",", 5)
	}
	channels, alpha, hasAlpha := strings.Cut(args, "/")
	parts := strings.Fields(channels)
	if len(parts) != 3 {
		return nil
	}
	if hasAlpha {
		parts = append(parts, alpha)
	}
	return parts
}
