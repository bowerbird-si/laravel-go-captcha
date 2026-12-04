package challenge

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The shared known-answer vectors from laravel-rust-captcha's conformance
// fixtures (testdata/conformance, copied unchanged; see SOURCE there).
type verifierFixture struct {
	Label   string   `json:"label"`
	Max     int      `json:"max_input_bytes"`
	Trim    []string `json:"trim"`
	Subkeys []struct {
		AppKey    string `json:"app_key"`
		SubkeyHex string `json:"subkey_hex"`
	} `json:"subkeys"`
	Vectors []struct {
		Answer           string  `json:"answer"`
		Input            string  `json:"input"`
		InputHex         *string `json:"input_hex"`
		Sensitive        bool    `json:"sensitive"`
		AppKey           string  `json:"app_key"`
		ID               string  `json:"id"`
		Profile          string  `json:"profile"`
		NormalizedAnswer string  `json:"normalized_answer"`
		NormalizedInput  *string `json:"normalized_input"`
		VerifierHex      string  `json:"verifier_hex"`
		Passes           bool    `json:"passes"`
		Note             string  `json:"note"`
	} `json:"vectors"`
	ProfileBinding struct {
		AppKey     string `json:"app_key"`
		ID         string `json:"id"`
		Answer     string `json:"answer"`
		DefaultHex string `json:"verifier_default_hex"`
		ContactHex string `json:"verifier_contact_hex"`
	} `json:"profile_binding"`
	PreviousKey struct {
		AppKey       string   `json:"app_key"`
		PreviousKeys []string `json:"previous_keys"`
		ID           string   `json:"id"`
		Profile      string   `json:"profile"`
		Answer       string   `json:"answer"`
		IssuedWith   string   `json:"issued_with"`
		VerifierHex  string   `json:"verifier_hex"`
		Passes       bool     `json:"passes"`
	} `json:"previous_key"`
}

// appKeyBytes decodes a Laravel APP_KEY the way the framework does.
func appKeyBytes(t *testing.T, key string) []byte {
	t.Helper()
	if rest, ok := strings.CutPrefix(key, "base64:"); ok {
		b, err := base64.StdEncoding.DecodeString(rest)
		if err != nil {
			t.Fatal(err)
		}

		return b
	}

	return []byte(key)
}

func TestSharedVerifierVectors(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/conformance/verifier.json")
	if err != nil {
		t.Fatal(err)
	}
	var f verifierFixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if f.Label != subkeyLabel || f.Max != MaxAnswerBytes || strings.Join(f.Trim, "") != " \t\n\f\r" {
		t.Fatalf("constants differ: %q %d %q", f.Label, f.Max, f.Trim)
	}
	for _, s := range f.Subkeys {
		if got := hex.EncodeToString(subkey(appKeyBytes(t, s.AppKey))); got != s.SubkeyHex {
			t.Errorf("subkey of %q = %s, want %s", s.AppKey, got, s.SubkeyHex)
		}
	}
	for i, v := range f.Vectors {
		key := appKeyBytes(t, v.AppKey)
		na, ok := Normalize(v.Answer, v.Sensitive)
		if !ok || na != v.NormalizedAnswer {
			t.Errorf("#%d %s: normalized answer %q, want %q", i, v.Note, na, v.NormalizedAnswer)
		}
		if got := hex.EncodeToString(Verifier(key, v.ID, v.Profile, na)); got != v.VerifierHex {
			t.Errorf("#%d %s: verifier %s, want %s", i, v.Note, got, v.VerifierHex)
		}
		input := v.Input
		if v.InputHex != nil {
			decoded, err := hex.DecodeString(*v.InputHex)
			if err != nil {
				t.Fatalf("#%d %s: invalid input_hex: %v", i, v.Note, err)
			}
			input = string(decoded)
		}
		ni, ok := Normalize(input, v.Sensitive)
		switch {
		case v.NormalizedInput == nil && ok:
			t.Errorf("#%d %s: input normalized to %q, want rejection", i, v.Note, ni)
		case v.NormalizedInput != nil && (!ok || ni != *v.NormalizedInput):
			t.Errorf("#%d %s: input normalized to %q (%v), want %q", i, v.Note, ni, ok, *v.NormalizedInput)
		}
		want, _ := hex.DecodeString(v.VerifierHex)
		if got := Matches([][]byte{key}, want, v.ID, v.Profile, input, v.Sensitive); got != v.Passes {
			t.Errorf("#%d %s: passes = %v, want %v", i, v.Note, got, v.Passes)
		}
	}

	pb := f.ProfileBinding
	key := appKeyBytes(t, pb.AppKey)
	if got := hex.EncodeToString(Verifier(key, pb.ID, "default", pb.Answer)); got != pb.DefaultHex {
		t.Errorf("profile binding default: %s", got)
	}
	contact, _ := hex.DecodeString(pb.ContactHex)
	if got := hex.EncodeToString(contact); got == pb.DefaultHex || Matches([][]byte{key}, contact, pb.ID, "default", pb.Answer, false) {
		t.Error("a contact verifier passes for the default profile")
	}

	pk := f.PreviousKey
	if got := hex.EncodeToString(Verifier(appKeyBytes(t, pk.IssuedWith), pk.ID, pk.Profile, pk.Answer)); got != pk.VerifierHex {
		t.Errorf("previous key verifier: %s", got)
	}
	keys := [][]byte{appKeyBytes(t, pk.AppKey)}
	for _, k := range pk.PreviousKeys {
		keys = append(keys, appKeyBytes(t, k))
	}
	want, _ := hex.DecodeString(pk.VerifierHex)
	if got := Matches(keys, want, pk.ID, pk.Profile, pk.Answer, false); got != pk.Passes {
		t.Errorf("previous key passes = %v", got)
	}
}
