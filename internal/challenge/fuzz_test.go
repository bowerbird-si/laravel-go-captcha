package challenge

import (
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

func FuzzCheck(f *testing.F) {
	f.Add("AbCdE", " ABCDE\r\n", false, false)
	f.Add("AbCdE", "abcde", true, false)
	f.Add("İΣ", "i̇σ", false, false)
	f.Add("é", "\xffé", false, false)
	f.Add("é", "\uFFFDé", false, false)
	f.Add("AbCdE", "AbCdE", false, true)
	f.Add("x", strings.Repeat("x", 256), true, false)
	f.Fuzz(func(t *testing.T, answer, input string, sensitive, huge bool) {
		if !utf8.ValidString(answer) || strings.ContainsRune(answer, utf8.RuneError) || len(answer) > 256 {
			return
		}
		if huge {
			input = strings.Repeat(" ", 1<<20) + input
		}

		s, now := memoryStore(), time.Now()
		issue(t, s, "k", Issue{
			Mode: Keyed, Profile: "default", Answer: answer,
			Sensitive: sensitive, Max: 1, Lifetime: time.Minute,
		}, now)
		want := Expect{Mode: Keyed, Profile: "default"}

		expected := len(input) <= 256 && utf8.ValidString(input) && !strings.ContainsRune(input, utf8.RuneError) &&
			fuzzNormalized(input, sensitive) == fuzzNormalized(answer, sensitive)
		v := check(t, s, "k", want, input, now)
		if passed := v.Kind == Passed; passed != expected {
			t.Fatalf("passed = %v, want %v (answer %q, input length %d)", passed, expected, answer, len(input))
		}
		if v.Kind != Passed && (v.Kind != Wrong || v.Remaining != 0) {
			t.Fatalf("incorrect input must use the single attempt: %+v", v)
		}
	})
}

// Compute the documented normalization independently of the verifier.
func fuzzNormalized(s string, sensitive bool) string {
	s = strings.Trim(s, " \t\n\f\r")
	if sensitive {
		return s
	}

	var out strings.Builder
	for _, r := range s {
		if r == 'İ' {
			out.WriteString("i̇")
		} else {
			out.WriteRune(unicode.ToLower(r))
		}
	}

	return out.String()
}
