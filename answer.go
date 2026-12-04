package captcha

import (
	"crypto/rand"
	"math/big"
	"strconv"
	"strings"

	"github.com/bowerbird-si/laravel-go-captcha/internal/challenge"
)

// randomIntN returns a uniform integer in [0, n) from the operating system's
// generator. PHP used rand() for answers; we never do.
func randomIntN(n int) int {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		panic("captcha: reading random bytes: " + err.Error())
	}

	return int(v.Int64())
}

// generate returns the characters to draw and the expected answer for a
// profile, as PHP's Captcha::generate does.
func generate(p Profile, alphabet []string) (text []string, answer string) {
	if p.Math {
		x, y := 10+randomIntN(21), 1+randomIntN(9)
		drawn := strconv.Itoa(x) + " + " + strconv.Itoa(y) + " = "

		return strings.Split(drawn, ""), strconv.Itoa(x + y)
	}
	alphabet = p.alphabet(alphabet)
	text = make([]string, p.Length)
	for i := range text {
		text[i] = drawnEntry(alphabet[randomIntN(len(alphabet))], p.Sensitive)
	}

	return text, strings.Join(text, "")
}

// drawnEntry shares the verifier's lowercase mapping but keeps whitespace in
// each entry, since it can appear inside the concatenated answer. Profile
// validation has already checked the entry against Normalize's input limits.
func drawnEntry(entry string, sensitive bool) string {
	if sensitive {
		return entry
	}
	lower, _ := challenge.Normalize(entry, false)
	core := strings.Trim(entry, " \t\n\f\r")
	before, after, _ := strings.Cut(entry, core)
	return before + lower + after
}
