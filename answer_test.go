package captcha

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestAnswersMatchPHP(t *testing.T) {
	var fixture map[string]struct {
		Math, Sensitive bool
		Length          int
		Alphabet        []string
		Expression      string
		X, Y            [2]int
		Answer          string
	}
	data, err := os.ReadFile("testdata/conformance/answers.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for name, want := range fixture {
		t.Run(name, func(t *testing.T) {
			p, ok := PHPProfiles()[name]
			if !ok {
				p = Defaults()
				p.Math = name == "mathy"
			}
			if p.Math != want.Math || p.Sensitive != want.Sensitive {
				t.Fatalf("Go profile math=%t sensitive=%t; PHP math=%t sensitive=%t", p.Math, p.Sensitive, want.Math, want.Sensitive)
			}
			seen := map[string]bool{}
			for range 512 {
				text, answer := generate(p, PHPCharacters())
				if p.Math {
					drawn := strings.Join(text, "")
					var x, y int
					if _, err := fmt.Sscanf(drawn, "%d + %d =", &x, &y); err != nil {
						t.Fatal(err)
					}
					expression := strings.NewReplacer("{x}", strconv.Itoa(x), "{y}", strconv.Itoa(y)).Replace(want.Expression)
					if x < want.X[0] || x > want.X[1] || y < want.Y[0] || y > want.Y[1] ||
						drawn != expression || want.Answer != "x + y" || answer != strconv.Itoa(x+y) {
						t.Fatalf("unexpected expression %q with answer %q", drawn, answer)
					}
					continue
				}
				if len(text) != want.Length || strings.Join(text, "") != answer {
					t.Fatalf("unexpected text %q with answer %q", text, answer)
				}
				for _, c := range text {
					if !slices.Contains(want.Alphabet, c) {
						t.Errorf("unexpected alphabet entry %q", c)
					}
					seen[c] = true
				}
			}
			if !p.Math && len(seen) != len(want.Alphabet) {
				t.Errorf("Go drew %d distinct characters; PHP has %d", len(seen), len(want.Alphabet))
			}
		})
	}
}

func TestProfileAlphabetKeepsMultiRuneEntries(t *testing.T) {
	p := Defaults()
	p.Characters = []string{"É\u0301A"}
	text, answer := generate(p, []string{"x"})
	if len(text) != p.Length || answer != strings.Repeat("é\u0301a", p.Length) {
		t.Fatalf("unexpected characters %q with answer %q", text, answer)
	}
}
