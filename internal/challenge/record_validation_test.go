package challenge

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestMalformedRecordsFailClosed(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name   string
		mutate func(*Record)
	}{
		{"unknown state", func(r *Record) { r.State = "unknown" }},
		{"negative attempts", func(r *Record) { r.Used = -1 }},
		{"negative limit", func(r *Record) { r.Max = -1 }},
		{"over the limit", func(r *Record) { r.Used = r.Max + 1 }},
		{"open at the limit", func(r *Record) { r.Used = r.Max }},
		{"premature exhaustion", func(r *Record) { r.State = StateExhausted }},
		{"no deadline", func(r *Record) { r.Deadline = 0 }},
		{"short verifier", func(r *Record) { r.Verifier = r.Verifier[:31] }},
		{"wrong id", func(r *Record) {
			r.ID = NewID()
			r.Verifier = Verifier(appKey, r.ID, r.Profile, "correct")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			s := memoryStore()
			r := issue(t, s, "k", Issue{
				Mode: Keyed, Profile: "default", Answer: "correct", Max: 1, Lifetime: time.Minute,
			}, now)
			id := r.ID
			tc.mutate(&r)
			raw, err := r.encode()
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Put(ctx, "k", raw, time.Minute); err != nil {
				t.Fatal(err)
			}
			want := Expect{Mode: Keyed, Profile: "default", ID: id}
			if v, err := Check(ctx, s, "k", [][]byte{appKey}, want, "correct", clockAt(now)); err == nil || v.Kind == Passed {
				t.Fatalf("malformed record returned %+v, %v", v, err)
			}
		})
	}
}

func FuzzKeyedID(f *testing.F) {
	f.Add(strings.Repeat("A", 22))
	f.Add(strings.Repeat("A", 21) + "B") // Nonzero padding bits.
	f.Add(strings.Repeat("A", 20) + "\r\n")
	f.Add(strings.Repeat("A", 22) + "==")
	f.Add("../captcha:k:test")
	f.Add("")
	f.Fuzz(func(t *testing.T, id string) {
		b, err := base64.RawURLEncoding.DecodeString(id)
		want := err == nil && len(b) == 16 && base64.RawURLEncoding.EncodeToString(b) == id
		if ValidID(id) != want {
			t.Fatalf("ValidID(%q) differs from canonical encoding", id)
		}
	})
}
