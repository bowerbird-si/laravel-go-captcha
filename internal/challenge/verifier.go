// Package challenge holds captcha challenge records and the rules for
// checking them. It is shared with laravel-rust-captcha: the verifier is
// byte-for-byte the same in both ports and is tested against shared
// known-answer vectors.
package challenge

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"strings"
	"unicode/utf8"
)

// MaxAnswerBytes is the longest answer that can be correct. Longer answers
// are wrong, and still count as an attempt.
const MaxAnswerBytes = 256

// subkeyLabel separates captcha verifiers from every other use of the app key.
const subkeyLabel = "laravel-captcha/v1/verifier"

// Verifier returns the verifier of answer for the challenge id of profile,
// keyed with the application key. answer must already be normalized with
// [Normalize].
//
//	subkey   = HMAC-SHA256(appKey, "laravel-captcha/v1/verifier")
//	verifier = HMAC-SHA256(subkey, u32be(len id) ‖ id ‖ u32be(len profile) ‖ profile ‖ u32be(len answer) ‖ answer)
func Verifier(appKey []byte, id, profile, answer string) []byte {
	mac := hmac.New(sha256.New, subkey(appKey))
	for _, part := range []string{id, profile, answer} {
		var size [4]byte
		binary.BigEndian.PutUint32(size[:], uint32(len(part)))
		mac.Write(size[:])
		mac.Write([]byte(part))
	}

	return mac.Sum(nil)
}

// subkey derives the verifier key from the application key.
func subkey(appKey []byte) []byte {
	sub := hmac.New(sha256.New, appKey)
	sub.Write([]byte(subkeyLabel))

	return sub.Sum(nil)
}

// Normalize prepares a submitted or generated answer for [Verifier]. It
// reports false for an overlong answer, invalid UTF-8, or the Unicode
// replacement character (U+FFFD). It trims ASCII
// whitespace and, unless sensitive, uses Unicode's full lowercase
// mapping without context, which differs from Go's simple mapping only for
// U+0130 (İ), whose full lowercase is "i̇".
func Normalize(answer string, sensitive bool) (string, bool) {
	if len(answer) > MaxAnswerBytes || !utf8.ValidString(answer) || strings.ContainsRune(answer, utf8.RuneError) {
		return "", false
	}
	answer = strings.Trim(answer, " \t\n\f\r")
	if !sensitive {
		answer = strings.ToLower(strings.ReplaceAll(answer, "İ", "i̇"))
	}

	return answer, true
}

// Matches reports whether answer is correct for the verifier, trying every
// application key so a rotated key still verifies open challenges. It
// compares in constant time.
func Matches(keys [][]byte, verifier []byte, id, profile, answer string, sensitive bool) bool {
	normalized, ok := Normalize(answer, sensitive)
	matched := false
	for _, key := range keys {
		// Always compute every candidate, so timing doesn't reveal which key
		// matched or whether the answer was too long.
		if hmac.Equal(Verifier(key, id, profile, normalized), verifier) && ok {
			matched = true
		}
	}

	return matched
}
