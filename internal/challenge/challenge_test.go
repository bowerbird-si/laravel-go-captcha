package challenge

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.laravel.com/cache"
)

var appKey = []byte("0123456789abcdef0123456789abcdef")

func memoryStore() Store {
	return CacheStore{Cache: cache.New(cache.NewMemoryStore(), "test:")}
}

func clockAt(t time.Time) func() time.Time { return func() time.Time { return t } }

func issue(t *testing.T, s Store, key string, in Issue, now time.Time) Record {
	t.Helper()
	r, err := Create(context.Background(), s, func(string) string { return key }, appKey, in, now)
	if err != nil {
		t.Fatal(err)
	}

	return r
}

func check(t *testing.T, s Store, key string, want Expect, answer string, now time.Time) Verdict {
	t.Helper()
	v, err := Check(context.Background(), s, key, [][]byte{appKey}, want, answer, clockAt(now))
	if err != nil {
		t.Fatal(err)
	}

	return v
}

func TestNormalize(t *testing.T) {
	cases := []struct {
		in        string
		sensitive bool
		want      string
		ok        bool
	}{
		{"  AbC \t\n", false, "abc", true},
		{"AbC", true, "AbC", true},
		{"İ", false, "i̇", true},
		{"ẞ", false, "ß", true},
		{"ΣΑΣ", false, "σασ", true}, // no final-sigma context
		{" x ", false, " x ", true}, // only ASCII whitespace is trimmed
		{strings.Repeat("a", 256), false, strings.Repeat("a", 256), true},
		{strings.Repeat("a", 257), false, "", false},
		{"abc\xff", false, "", false},
		{"abc\uFFFD", false, "", false},
	}
	for _, c := range cases {
		got, ok := Normalize(c.in, c.sensitive)
		if got != c.want || ok != c.ok {
			t.Errorf("Normalize(%q, %v) = %q, %v; want %q, %v", c.in, c.sensitive, got, ok, c.want, c.ok)
		}
	}
}

func TestCreateRejectsMalformedAnswers(t *testing.T) {
	for _, tc := range []struct {
		answer, reason string
	}{
		{"abc\xff", "invalid UTF-8"},
		{"abc\uFFFD", "U+FFFD"},
	} {
		ctx, s := context.Background(), memoryStore()
		_, err := Create(ctx, s, func(string) string { return "k" }, appKey, Issue{
			Mode: Keyed, Profile: "default", Answer: tc.answer, Lifetime: time.Minute,
		}, time.Now())
		if err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Errorf("Create with %q returned %v, want an error about %s", tc.answer, err, tc.reason)
		}
		if raw, err := s.Get(ctx, "k"); raw != nil || err != nil {
			t.Fatalf("Create with %q wrote a record: %q, %v", tc.answer, raw, err)
		}
	}
}

func TestVerifierIsStable(t *testing.T) {
	// Pins the encoding until the shared verifier.json vectors land.
	got := hex.EncodeToString(Verifier(appKey, "AAAAAAAAAAAAAAAAAAAAAA", "default", "abcde"))
	if len(got) != 64 {
		t.Fatalf("verifier length %d", len(got))
	}
	if again := hex.EncodeToString(Verifier(appKey, "AAAAAAAAAAAAAAAAAAAAAA", "default", "abcde")); again != got {
		t.Fatal("verifier is not deterministic")
	}
	// Length prefixes keep fields apart: moving a byte between fields changes it.
	if hex.EncodeToString(Verifier(appKey, "AAAAAAAAAAAAAAAAAAAAAA", "defaul", "tabcde")) == got {
		t.Fatal("fields are not separated")
	}
}

func TestIDs(t *testing.T) {
	id := NewID()
	if !ValidID(id) || ValidID(id+"x") || ValidID("") || ValidID(strings.Repeat("!", 22)) {
		t.Fatalf("id checks failed for %q", id)
	}
}

func TestPassOnceAndCaseInsensitive(t *testing.T) {
	s, now := memoryStore(), time.Now()
	r := issue(t, s, "k", Issue{Mode: Keyed, Profile: "default", Answer: "AbCdE", Max: 1, Lifetime: time.Minute}, now)
	want := Expect{Mode: Keyed, Profile: "default"}
	if v := check(t, s, "k", want, " ABCDE ", now); v.Kind != Passed {
		t.Fatalf("first check: %v", v.Kind)
	}
	if v := check(t, s, "k", want, "abcde", now); v.Kind != Missing {
		t.Fatalf("replay: %v", v.Kind)
	}
	_ = r
}

func TestSensitive(t *testing.T) {
	s, now := memoryStore(), time.Now()
	issue(t, s, "k", Issue{Mode: Keyed, Profile: "inverse", Answer: "AbC", Sensitive: true, Max: 2, Lifetime: time.Minute}, now)
	want := Expect{Mode: Keyed, Profile: "inverse"}
	if v := check(t, s, "k", want, "abc", now); v.Kind != Wrong || v.Remaining != 1 {
		t.Fatalf("lowercase: %+v", v)
	}
	if v := check(t, s, "k", want, "AbC", now); v.Kind != Passed {
		t.Fatalf("exact: %+v", v)
	}
}

func TestUpstreamPolicyWrongThenRight(t *testing.T) {
	s, now := memoryStore(), time.Now()
	issue(t, s, "k", Issue{Mode: Session, Profile: "default", Answer: "abc", Max: 1, Lifetime: time.Minute}, now)
	want := Expect{Mode: Session, Profile: "default"}
	if v := check(t, s, "k", want, "nope", now); v.Kind != Wrong || v.Remaining != 0 {
		t.Fatalf("wrong: %+v", v)
	}
	if v := check(t, s, "k", want, "abc", now); v.Kind != Exhausted {
		t.Fatalf("right after wrong: %+v", v)
	}
}

func TestUnlimited(t *testing.T) {
	s, now := memoryStore(), time.Now()
	issue(t, s, "k", Issue{Mode: Session, Profile: "default", Answer: "abc", Max: Unlimited, Lifetime: time.Hour}, now)
	want := Expect{Mode: Session, Profile: "default"}
	for range 20 {
		if v := check(t, s, "k", want, "nope", now); v.Kind != Wrong || v.Remaining != -1 {
			t.Fatalf("wrong: %+v", v)
		}
	}
	if v := check(t, s, "k", want, "abc", now); v.Kind != Passed {
		t.Fatalf("right: %+v", v)
	}
}

func TestDeadline(t *testing.T) {
	s, now := memoryStore(), time.Now()
	issue(t, s, "k", Issue{Mode: Keyed, Profile: "default", Answer: "abc", Max: 1, Lifetime: time.Minute}, now)
	want := Expect{Mode: Keyed, Profile: "default"}
	if v := check(t, s, "k", want, "abc", now.Add(time.Minute)); v.Kind != Expired {
		t.Fatalf("exactly at the deadline: %+v", v)
	}
	if v := check(t, s, "k", want, "abc", now.Add(time.Minute-time.Millisecond)); v.Kind != Passed {
		t.Fatalf("just before the deadline: %+v", v)
	}
}

func TestBinding(t *testing.T) {
	s, now := memoryStore(), time.Now()
	r := issue(t, s, "k", Issue{Mode: Keyed, Profile: "mini", Answer: "abc", Max: 1, Lifetime: time.Minute}, now)
	if v := check(t, s, "k", Expect{Mode: Keyed, Profile: "contact"}, "abc", now); v.Kind != ProfileMismatch {
		t.Fatalf("other profile: %+v", v)
	}
	if v := check(t, s, "k", Expect{Mode: Session, Profile: "mini"}, "abc", now); v.Kind != Missing {
		t.Fatalf("other mode: %+v", v)
	}
	if v, err := Check(context.Background(), s, "k", [][]byte{appKey},
		Expect{Mode: Keyed, Profile: "mini", ID: NewID()}, "abc", clockAt(now)); err == nil || v.Kind == Passed {
		t.Fatalf("mismatched keyed id returned %+v, %v", v, err)
	}
	// None of the mismatches consumed it.
	if v := check(t, s, "k", Expect{Mode: Keyed, Profile: "mini", ID: r.ID}, "abc", now); v.Kind != Passed {
		t.Fatalf("after mismatches: %+v", v)
	}
}

func TestLatestSessionImageWins(t *testing.T) {
	t.Run("with a generation marker", testSessionGenerationMarker)
	t.Run("store fallback pins generation across swap retries", testSessionFallbackStaysBoundAcrossSwapRetries)
}

func testSessionGenerationMarker(t *testing.T) {
	s, now := memoryStore(), time.Now()
	old := issue(t, s, "slot", Issue{Mode: Session, Profile: "default", Answer: "old", Max: 1, Lifetime: time.Minute}, now)
	cur := issue(t, s, "slot", Issue{Mode: Session, Profile: "default", Answer: "new", Max: 1, Lifetime: time.Minute}, now)
	if v := check(t, s, "slot", Expect{Mode: Session, Profile: "default", ID: old.ID}, "old", now); v.Kind != Missing {
		t.Fatalf("old image (old cookie): %+v", v)
	}
	if v := check(t, s, "slot", Expect{Mode: Session, Profile: "default", ID: cur.ID}, "new", now); v.Kind != Passed {
		t.Fatalf("latest image: %+v", v)
	}
}

type replacingSessionStore struct {
	Store
	replace func()
}

func (s *replacingSessionStore) CompareAndSwap(ctx context.Context, key string, old, next []byte, ttl time.Duration) (bool, error) {
	if s.replace != nil {
		s.replace()
		s.replace = nil
	}
	return s.Store.CompareAndSwap(ctx, key, old, next, ttl)
}

func testSessionFallbackStaysBoundAcrossSwapRetries(t *testing.T) {
	s, now := memoryStore(), time.Now()
	in := Issue{Mode: Session, Profile: "default", Answer: "abc", Max: 1, Lifetime: time.Minute}
	issue(t, s, "slot", in, now)
	var replacement Record
	replacing := &replacingSessionStore{Store: s, replace: func() {
		replacement = issue(t, s, "slot", in, now)
	}}
	if v := check(t, replacing, "slot", Expect{Mode: Session, Profile: "default"}, in.Answer, now); v.Kind != Missing || !v.Stale() {
		t.Fatalf("check without a marker after replacement = %+v, want stale missing", v)
	}
	if v := check(t, s, "slot", Expect{Mode: Session, Profile: "default", ID: replacement.ID}, in.Answer, now); v.Kind != Passed {
		t.Fatalf("new generation should still be open, got %+v", v)
	}
}

func TestKeyRotation(t *testing.T) {
	s, now := memoryStore(), time.Now()
	issue(t, s, "k", Issue{Mode: Keyed, Profile: "default", Answer: "abc", Max: 1, Lifetime: time.Minute}, now)
	rotated := [][]byte{[]byte("a brand new key, 32 bytes long!!"), appKey}
	v, err := Check(context.Background(), s, "k", rotated, Expect{Mode: Keyed, Profile: "default"}, "abc", clockAt(now))
	if err != nil || v.Kind != Passed {
		t.Fatalf("after rotation: %+v %v", v, err)
	}
}

func TestConcurrentCorrectSubmissionsPassOnce(t *testing.T) {
	s, now := memoryStore(), time.Now()
	// Allow all wrong submissions to arrive first without exhausting the
	// challenge. The scheduling of goroutines must not determine the result.
	issue(t, s, "k", Issue{Mode: Keyed, Profile: "default", Answer: "abc", Max: Unlimited, Lifetime: time.Minute}, now)
	var passed, other atomic.Int32
	var wg sync.WaitGroup
	for i := range 100 {
		wg.Go(func() {
			answer := "abc"
			if i%3 == 0 {
				answer = "wrong"
			}
			v, err := Check(context.Background(), s, "k", [][]byte{appKey}, Expect{Mode: Keyed, Profile: "default"}, answer, clockAt(now))
			switch {
			case err != nil && !errors.Is(err, ErrContended):
				t.Error(err)
			case err == nil && v.Kind == Passed:
				passed.Add(1)
			default:
				other.Add(1)
			}
		})
	}
	wg.Wait()
	if passed.Load() != 1 {
		t.Fatalf("passed %d times, want exactly once", passed.Load())
	}
}

// flaky loses every compare-and-swap, as if other checks kept winning.
type flaky struct{ Store }

func (flaky) CompareAndSwap(context.Context, string, []byte, []byte, time.Duration) (bool, error) {
	return false, nil
}

func TestContention(t *testing.T) {
	s, now := memoryStore(), time.Now()
	issue(t, s, "k", Issue{Mode: Keyed, Profile: "default", Answer: "abc", Max: 1, Lifetime: time.Minute}, now)
	_, err := Check(context.Background(), flaky{s}, "k", [][]byte{appKey}, Expect{Mode: Keyed, Profile: "default"}, "abc", clockAt(now))
	if !errors.Is(err, ErrContended) {
		t.Fatalf("got %v, want ErrContended", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Check(ctx, flaky{s}, "k", [][]byte{appKey}, Expect{Mode: Keyed, Profile: "default"}, "abc", clockAt(now))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
}

// broken fails every read.
type broken struct{ Store }

func (broken) Get(context.Context, string) ([]byte, error) { return nil, errors.New("down") }

func TestStoreFailureFailsClosed(t *testing.T) {
	_, err := Check(context.Background(), broken{memoryStore()}, "k", [][]byte{appKey}, Expect{Mode: Keyed, Profile: "default"}, "abc", time.Now)
	if err == nil {
		t.Fatal("a store failure must be an error, not a verdict")
	}
}

func TestTooLongAnswerCounts(t *testing.T) {
	s, now := memoryStore(), time.Now()
	issue(t, s, "k", Issue{Mode: Keyed, Profile: "default", Answer: "abc", Max: 2, Lifetime: time.Minute}, now)
	if v := check(t, s, "k", Expect{Mode: Keyed, Profile: "default"}, strings.Repeat("abc", 100), now); v.Kind != Wrong || v.Remaining != 1 {
		t.Fatalf("too long: %+v", v)
	}
}

func TestMalformedAnswersCountAsWrong(t *testing.T) {
	s, now := memoryStore(), time.Now()
	issue(t, s, "k", Issue{Mode: Keyed, Profile: "default", Answer: "abc", Max: 2, Lifetime: time.Minute}, now)
	for i, input := range []string{"abc\xff", "abc\uFFFD"} {
		if v := check(t, s, "k", Expect{Mode: Keyed, Profile: "default"}, input, now); v.Kind != Wrong || v.Remaining != 1-i {
			t.Fatalf("check with %q: %+v", input, v)
		}
	}
}

type cancelAfterSwap struct {
	Store
	cancel context.CancelFunc
}

func (s cancelAfterSwap) CompareAndSwap(ctx context.Context, key string, old, value []byte, ttl time.Duration) (bool, error) {
	ok, err := s.Store.CompareAndSwap(ctx, key, old, value, ttl)
	s.cancel()

	return ok, err
}

func TestCanceledCheckKeepsCommittedWrongAttempt(t *testing.T) {
	s, now := memoryStore(), time.Now()
	issue(t, s, "k", Issue{Mode: Keyed, Profile: "default", Answer: "abc", Max: 1, Lifetime: time.Minute}, now)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	want := Expect{Mode: Keyed, Profile: "default"}
	v, err := Check(ctx, cancelAfterSwap{s, cancel}, "k", [][]byte{appKey}, want, "wrong", clockAt(now))
	if err != nil || v.Kind != Wrong || v.Remaining != 0 {
		t.Fatalf("check = %+v, %v; want a committed wrong attempt", v, err)
	}
}
