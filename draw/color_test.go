package draw

import (
	"fmt"
	"image/color"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"golang.org/x/image/colornames"
)

func TestParseColor(t *testing.T) {
	for _, test := range []struct {
		input string
		want  color.NRGBA
	}{
		{"#12a", color.NRGBA{R: 17, G: 34, B: 170, A: 255}},
		{"abc4", color.NRGBA{R: 170, G: 187, B: 204, A: 68}},
		{"ff00ff", color.NRGBA{R: 255, B: 255, A: 255}},
		{"#aaBBccdd", color.NRGBA{R: 170, G: 187, B: 204, A: 221}},
		{"rgb(123, 20, 0)", color.NRGBA{R: 123, G: 20, A: 255}},
		{"rgb(123 20 0 / 25%)", color.NRGBA{R: 123, G: 20, A: 64}},
		{"rgba(0, 255, 75%, .5)", color.NRGBA{G: 255, B: 191, A: 128}},
		{"rgba(100%,0%,0%,0%)", color.NRGBA{R: 255}},
		{"  AliceBlue  ", color.NRGBA(colornames.Aliceblue)},
		{"rebeccapurple", color.NRGBA{R: 102, G: 51, B: 153, A: 255}},
		{"transparent", color.NRGBA{}},
	} {
		got, err := ParseColor(test.input)
		if got != test.want || err != nil {
			t.Errorf("%q: got %v, %v; want %v", test.input, got, err, test.want)
		}
	}
}

func TestInvalidColors(t *testing.T) {
	for _, input := range []string{
		"hsl(0, 0%, 0%)", "rgb(1000,0,0)", "rgb(0 101% 0)", "rgb(-1,0,0)",
		"rgba(0,0,0,1.1)", "rgb(0 0 0 / 101%)", "rgb(0,0,0 / 0.5)",
		"rgb(0,0)", "rgb(0 0 0 0.5)", "rgba(NaN,0,0,1)", "##fff", "#black", "12345",
	} {
		if _, err := ParseColor(input); err == nil {
			t.Errorf("accepted invalid colour %q", input)
		}
	}
}

func FuzzParseColor(f *testing.F) {
	hex := regexp.MustCompile(`^#?(?:[a-f0-9]{3,4}|[a-f0-9]{6}|[a-f0-9]{8})$`)
	num := `(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)%?`
	comma := regexp.MustCompile(`^rgba?\(\s*` + num + `(?:\s*,\s*` + num + `){2,3}\s*\)$`)
	space := regexp.MustCompile(`^rgba?\(\s*` + num + `(?:\s+` + num + `){2}(?:\s*/\s*` + num + `)?\s*\)$`)
	for _, seed := range []string{
		"#ffe12ace", "grey", "rgb(0,255,1)", "rgba(10%, 100%, 0%, 0.1)", "rgb(1000,0,0)",
		"rgba(0,0,0,1.1)", "rgb(0,0,0,0.5,0)", "rgba(NaN,0,0,1)", "rgb(0x1,0,0)", "hsl(1,2%,3%)",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		c, err := ParseColor(value)
		if err != nil {
			if err.Error() != "invalid colour "+strconv.Quote(value) {
				t.Fatalf("error omits rejected colour: %v", err)
			}
			return
		}
		if c2, err := ParseColor(fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A)); c != c2 || err != nil {
			t.Fatalf("cannot round-trip %q as hex: %v != %v (%v)", value, c, c2, err)
		}
		s := strings.ToLower(strings.TrimSpace(value))
		_, named := colornames.Map[s]
		// TrimSpace also permits Unicode whitespace around each argument.
		s = strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) {
				return ' '
			}
			return r
		}, s)
		if !named && s != "transparent" && s != "rebeccapurple" && !hex.MatchString(s) && !comma.MatchString(s) && !space.MatchString(s) {
			t.Fatalf("accepted %q outside the supported colour syntax", value)
		}
	})
}
