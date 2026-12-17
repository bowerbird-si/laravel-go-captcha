package captcha_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	captcha "github.com/bowerbird-si/laravel-go-captcha"
	"github.com/bowerbird-si/laravel-go-captcha/captchatest"
	"github.com/bowerbird-si/laravel-go-captcha/internal/challenge"
)

func issueKey(t *testing.T, ctx context.Context, profile string) string {
	t.Helper()
	ch, err := captcha.Issue(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	return ch.Key
}

func assertKeyCheck(t *testing.T, ctx context.Context, key, answer, profile string, want captcha.Kind) {
	t.Helper()
	v, err := captcha.From(ctx).CheckKeyed(ctx, key, answer, profile)
	if err != nil || v.Kind != want {
		t.Fatalf("check = %+v, %v; want %v", v, err, want)
	}
}

type interruptedStore struct {
	cache.Store
	cancelOnRead context.CancelFunc
	loseSwaps    bool
	swaps        int
}

func (s *interruptedStore) Get(ctx context.Context, key string) ([]byte, error) {
	raw, err := s.Store.Get(ctx, key)
	if s.cancelOnRead != nil {
		s.cancelOnRead()
		s.cancelOnRead = nil
		// go.laravel.com v0.4.0 propagates POST parent cancellation via
		// context.AfterFunc; wait for the derived request context to observe it.
		<-ctx.Done()
	}
	return raw, err
}

func (s *interruptedStore) CompareAndSwap(ctx context.Context, key string, old, value []byte, ttl time.Duration) (bool, error) {
	s.swaps++
	if s.loseSwaps {
		return false, nil
	}
	return s.Store.CompareAndSwap(ctx, key, old, value, ttl)
}

func TestInterruptedCheckFailsClosed(t *testing.T) {
	for _, want := range []error{context.Canceled, captcha.ErrContended} {
		t.Run(want.Error(), func(t *testing.T) {
			store := &interruptedStore{Store: cache.NewMemoryStore()}
			pkg := newTestCaptcha(func(c *captcha.Config) {
				c.Throttle, c.Failures = 0, 0
				c.TrustStore = true
			})
			rec := captchatest.Record(pkg)
			var key, answer string
			client := laraveltest.New(t, laravel.Options{
				Cache:    store,
				Packages: []laravel.Package{pkg},
				Routes: laravel.Routes{Bare: func(route *routing.Router, _ *config.Config) {
					route.Post("/check", func(r *web.Request) *web.Response {
						ok, err := captcha.CheckKey(r, key, answer, "default")
						if ok || !errors.Is(err, want) {
							t.Errorf("interrupted check = %v, %v; want false, %v", ok, err, want)
						}
						if ok {
							return web.Text("passed")
						}
						return web.Abort(http.StatusServiceUnavailable)
					})
				}},
			})
			key = issueKey(t, client.Context(), "default")
			answer = rec.AnswerFor(t, key)
			store.swaps = 0

			request := client
			wantSwaps := challenge.MaxSwaps
			if want == context.Canceled {
				wantSwaps = 0
				request = client.WithContext(func(ctx context.Context) context.Context {
					ctx, cancel := context.WithCancel(ctx)
					store.cancelOnRead = cancel
					t.Cleanup(cancel)
					return ctx
				})
			} else {
				store.loseSwaps = true
			}
			request.Post("/check", nil).AssertStatus(http.StatusServiceUnavailable)
			if store.swaps != wantSwaps {
				t.Fatalf("swap calls = %d, want %d", store.swaps, wantSwaps)
			}
			store.loseSwaps = false
			assertKeyCheck(t, client.Context(), key, answer, "default", captcha.Passed)
			assertKeyCheck(t, client.Context(), key, answer, "default", captcha.Missing)
		})
	}
}

func TestCheckAtDeadline(t *testing.T) {
	for _, tc := range []struct {
		name   string
		offset time.Duration
		want   captcha.Kind
	}{
		{"one_millisecond_before", -time.Millisecond, captcha.Passed},
		{"at_exact_deadline", 0, captcha.Expired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, rec := newApp(t)
			client.FreezeSecond()
			ctx := client.Context()
			key := issueKey(t, ctx, "default")
			deadline := captcha.From(ctx).Config().Profiles["default"].Expire

			// Keep the cached record around past the deadline to exercise the
			// check's deadline even when a backend retains an expired record.
			raw := cachedRecord[json.RawMessage](t, ctx, "captcha:k:"+key)
			if err := cache.From(ctx).Put(ctx, "captcha:k:"+key, raw, deadline+time.Minute); err != nil {
				t.Fatal(err)
			}
			client.Travel(deadline + tc.offset)
			assertKeyCheck(t, ctx, key, rec.AnswerFor(t, key), "default", tc.want)
		})
	}
}

func TestKeyedBindingDoesNotConsume(t *testing.T) {
	client, rec := newApp(t)
	ctx := client.Context()
	key := issueKey(t, ctx, "mini")
	answer := rec.AnswerFor(t, key)
	assertKeyCheck(t, ctx, key, answer, "default", captcha.ProfileMismatch)

	slot := "captcha:k:" + key
	ch := cachedRecord[challenge.Record](t, ctx, slot)
	if ch.State != challenge.StateOpen || ch.Used != 0 {
		t.Fatal("profile mismatch changed the challenge")
	}
	ch.Mode = challenge.Session
	if err := cache.From(ctx).Put(ctx, slot, ch, time.Minute); err != nil {
		t.Fatal(err)
	}
	// Deliberately place the session record where keyed lookup will find
	// it. Separate key namespaces would otherwise hide a missing mode check.
	assertKeyCheck(t, ctx, key, answer, "mini", captcha.Missing)
	got := cachedRecord[challenge.Record](t, ctx, slot)
	if got.State != challenge.StateOpen || got.Used != 0 {
		t.Fatalf("mismatched check changed the record to %v after %d attempts", got.State, got.Used)
	}
	ch.Mode = challenge.Keyed
	if err := cache.From(ctx).Put(ctx, slot, ch, time.Minute); err != nil {
		t.Fatal(err)
	}
	otherKey := issueKey(t, ctx, "mini")
	if err := cache.From(ctx).Put(ctx, "captcha:k:"+otherKey, ch, time.Minute); err != nil {
		t.Fatal(err)
	}
	if v, err := captcha.From(ctx).CheckKeyed(ctx, otherKey, answer, "mini"); err == nil || v.Kind == captcha.Passed {
		t.Fatalf("check under a different key = %+v, %v", v, err)
	}
	assertKeyCheck(t, ctx, key, answer, "mini", captcha.Passed)
}

func cachedRecord[T any](t *testing.T, ctx context.Context, key string) T {
	t.Helper()
	value, ok, err := cache.From(ctx).Get[T](ctx, key)
	if !ok || err != nil {
		t.Fatalf("cache lookup for %q: found = %v, err = %v", key, ok, err)
	}
	return value
}

func TestKeyedTabsAndReplay(t *testing.T) {
	client, rec := newApp(t)
	type submission struct {
		key, answer string
	}
	var forms [2]submission
	for i := range forms {
		key := responseKey(t, client.GetJSON("/captcha/api").AssertOK())
		forms[i] = submission{key, rec.AnswerFor(t, key)}
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, form := range forms {
		wg.Go(func() {
			<-start
			submitKeyed(client, form.key, form.answer).AssertOK()
			submitKeyed(client, form.key, form.answer).AssertUnprocessable()
		})
	}
	close(start)
	wg.Wait()
}

func submitKeyed(client *laraveltest.Client, key, answer string) *webtest.Response {
	return client.PostJSON("/api/keyed", map[string]string{"captcha_key": key, "captcha": answer})
}

func securityKeyedRoutes(route *routing.Router, _ *config.Config) {
	route.Post("/keyed", func(r *web.Request) *web.Response {
		if _, err := r.Validate[KeyedForm](); err != nil {
			return web.Fail(err)
		}
		return web.Text("ok")
	})
}

func responseKey(t *testing.T, res *webtest.Response) string {
	t.Helper()
	var body struct{ Key string }
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatal(err)
	}
	if !challenge.ValidID(body.Key) {
		t.Fatal("API response lacks an opaque challenge ID")
	}
	return body.Key
}

func TestAnswersAndVerifiersStayOffTheWire(t *testing.T) {
	// Equal, long answers make ID independence deterministic and avoid
	// accidental substrings in binary images or randomized headers.
	const part = "Q7mX"
	answer := strings.Repeat(part, 5)
	pkg := newTestCaptcha(func(c *captcha.Config) {
		c.SingleProcess = true
		p := captcha.Defaults()
		p.Characters = []string{part}
		p.Sensitive = true
		c.Profiles["contact"], c.Profiles["default"] = p, p
	})
	answers := captchatest.Record(pkg)
	client := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{pkg},
		Routes: laravel.Routes{
			API: securityKeyedRoutes,
			Web: func(route *routing.Router, _ *config.Config) {
				route.Get("/contact", func(r *web.Request) *web.Response { return web.Text("form") })
				route.Post("/contact", func(r *web.Request) *web.Response {
					if _, err := r.Validate[ContactForm](); err != nil {
						return web.Fail(err)
					}
					return web.Text("sent")
				})
			},
		},
	})

	image := client.Get("/captcha/contact").AssertOK()
	if answers.Answer(t, "contact") != answer {
		t.Fatal("session profile did not issue the expected test answer")
	}
	sess := image.Request.Session()
	marker, ok := sess.Value[map[string]string]("captcha")
	if !ok || !challenge.ValidID(marker["contact"]) {
		t.Fatal("session lacks the contact generation marker")
	}
	sum := sha256.Sum256([]byte(sess.ID()))
	rec := cachedRecord[challenge.Record](t, client.Context(), "captcha:s:"+hex.EncodeToString(sum[:16])+":contact")
	scanResponse(t, image, answer, rec.Verifier)

	// A correct answer submitted alongside invalid form data must never
	// appear in flashed input, including within the stored session.
	rejected := client.From("/contact").Post("/contact", form("", answer)).
		AssertRedirect("/contact").AssertInvalid("message").AssertValid("captcha")
	scanResponse(t, rejected, answer, rec.Verifier)

	var first string
	for range 2 {
		res := client.GetJSON("/captcha/api").AssertOK().AssertCookieMissing("laravel_session")
		key := responseKey(t, res)
		if answers.AnswerFor(t, key) != answer {
			t.Fatal("keyed profile did not issue the expected test answer")
		}
		if key == first || strings.Contains(key, answer) {
			t.Fatal("issues with equal answers must have distinct IDs that exclude the answer")
		}
		first = key
		rec := cachedRecord[challenge.Record](t, client.Context(), "captcha:k:"+key)
		scanResponse(t, res, answer, rec.Verifier)
		var body struct{ Img string }
		if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
			t.Fatal(err)
		}
		encoded, ok := strings.CutPrefix(body.Img, "data:image/jpeg;base64,")
		if !ok {
			t.Fatal("keyed response lacks a JPEG data URI")
		}
		jpeg, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatal(err)
		}
		assertNoCaptchaMaterial(t, "decoded API image", string(jpeg), answer, rec.Verifier)
		if res.Request.HasSession() {
			t.Error("keyed image route accessed a session")
		}
		scanResponse(t, submitKeyed(client, key, answer).AssertOK(), answer, rec.Verifier)
		scanResponse(t, submitKeyed(client, key, answer).AssertUnprocessable(), answer, rec.Verifier)
	}
}

func scanResponse(t *testing.T, res *webtest.Response, answer string, verifier []byte) {
	t.Helper()
	if len(verifier) != 32 {
		t.Fatal("expected a stored SHA-256 verifier")
	}
	scan := func(where, value string) {
		assertNoCaptchaMaterial(t, where, value, answer, verifier)
	}

	for _, hop := range append(append([]*webtest.Response(nil), res.Redirects...), res) {
		scan("body", hop.Body)
		for name, values := range hop.Header {
			scan("header name", name)
			for _, value := range values {
				scan(name, value)
			}
		}
		for _, cookie := range (&http.Response{Header: hop.Header}).Cookies() {
			scan("cookie name", cookie.Name)
			scan("cookie value", cookie.Value)
		}
		if hop.Request != nil && hop.Request.HasSession() {
			data, err := json.Marshal(hop.Request.Session().All())
			if err != nil {
				t.Fatal(err)
			}
			scan("session", string(data))
		}
	}
}

func assertNoCaptchaMaterial(t *testing.T, where, value, answer string, verifier []byte) {
	t.Helper()
	secrets := []string{answer, base64.StdEncoding.EncodeToString([]byte(answer)),
		string(verifier), hex.EncodeToString(verifier),
		base64.StdEncoding.EncodeToString(verifier), base64.RawStdEncoding.EncodeToString(verifier),
		base64.URLEncoding.EncodeToString(verifier), base64.RawURLEncoding.EncodeToString(verifier)}
	for _, secret := range secrets {
		if strings.Contains(value, secret) {
			t.Errorf("response leaked captcha material in %s", where)
		}
	}
}

func TestDefaultFailureLimitOnUnlimitedMath(t *testing.T) {
	t.Run("math requires a low attempt limit", assertMathProfileRequiresOneToThreeAttempts)
	t.Run("unlimited text still uses the failure quota", assertDefaultFailureLimitOnUnlimitedProfile)
}

func assertDefaultFailureLimitOnUnlimitedProfile(t *testing.T) {
	t.Helper()
	pkg := newTestCaptcha(func(c *captcha.Config) {
		c.SingleProcess = true
		p := captcha.Defaults()
		p.Attempts, p.Expire = captcha.Unlimited, 2*time.Minute
		c.Profiles["default"] = p
	})
	rec := captchatest.Record(pkg)
	client := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{pkg},
		Routes:   laravel.Routes{API: securityKeyedRoutes},
	}).FreezeSecond()
	key := issueKey(t, client.Context(), "default")
	answer := rec.AnswerFor(t, key)

	const (
		guess   = "incorrect-answer"
		wrong   = "The captcha is incorrect."
		limited = "Too many wrong answers. Please try again in a minute."
	)
	for range 10 {
		submitKeyed(client, key, guess).AssertUnprocessable().AssertInvalidMessage("captcha", wrong)
	}
	for _, rejected := range []string{guess, answer} {
		submitKeyed(client, key, rejected).AssertUnprocessable().AssertInvalidMessage("captcha", limited)
	}

	// A different client can still make a first guess without inheriting
	// the attacker's bucket, even though both target the same challenge.
	submitKeyed(client.WithIP("192.0.2.2"), key, guess).AssertUnprocessable().
		AssertInvalidMessage("captcha", "The captcha is incorrect.")
	client.Travel(time.Minute)
	submitKeyed(client, key, answer).AssertOK()
}

func unlimitedProfile(c *captcha.Config) {
	c.Failures = 10
	p := captcha.Defaults()
	p.Attempts, p.Expire = captcha.Unlimited, 2*time.Minute
	c.Profiles["default"] = p
}

func TestConcurrentFailureLimitMemory(t *testing.T) {
	pkg := newTestCaptcha(unlimitedProfile, func(c *captcha.Config) {
		c.SingleProcess = true
	})
	app := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{pkg}}).Freeze()
	assertConcurrentFailureLimit(t, app, app)
}

func TestConcurrentFailureLimitPostgres(t *testing.T) {
	url := postgresURL(t)
	a, _ := dbApp(t, url, testKey, unlimitedProfile)
	b, _ := dbApp(t, url, testKey, unlimitedProfile)
	createCacheTables(t, a)
	// This scratch table still takes real row locks. Skip WAL flushes so
	// unrelated disk writes can't consume the cache operation's deadline.
	if _, err := db.Exec(a.Context(), "alter table cache set unlogged"); err != nil {
		t.Fatal(err)
	}
	freezeTogether(a, b)
	assertConcurrentFailureLimit(t, a, b)
}

func freezeTogether(a, b *laraveltest.Client) {
	a.Freeze()
	b.TravelTo(date.Now(a.Context()))
}

func assertConcurrentFailureLimit(t *testing.T, a, b *laraveltest.Client) {
	t.Helper()
	key := issueKey(t, a.Context(), "default")
	var wrong, throttled atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	contexts := []context.Context{a.Context(), b.Context()}
	for i := range 50 {
		ctx := contexts[i%len(contexts)]
		wg.Go(func() {
			<-start
			v, err := captcha.From(ctx).CheckKeyed(ctx, key, "wrong", "default")
			switch {
			case err == nil && v.Kind == captcha.Wrong:
				wrong.Add(1)
			case errors.Is(err, captcha.ErrTooManyFailures):
				throttled.Add(1)
			default:
				t.Errorf("check returned %+v, %v", v, err)
			}
		})
	}
	close(start)
	wg.Wait()

	record := cachedRecord[challenge.Record](t, a.Context(), "captcha:k:"+key)
	if wrong.Load() != 10 || throttled.Load() != 40 || record.Used != 10 {
		t.Fatalf("wrong = %d, throttled = %d, attempts = %d; want 10, 40, 10", wrong.Load(), throttled.Load(), record.Used)
	}
	sum := sha256.Sum256([]byte("default:global"))
	bucket := fmt.Sprintf("captcha:fail:%x:%d", sum[:16], date.Now(a.Context()).Truncate(time.Minute).Unix())
	if failures := cachedRecord[int](t, a.Context(), bucket); failures != 10 {
		t.Fatalf("stored failures = %d, want 10", failures)
	}
}

func TestNonWrongChecksReturnFailureQuota(t *testing.T) {
	pkg := newTestCaptcha(func(c *captcha.Config) {
		c.Throttle, c.Failures = 0, 1
		c.SingleProcess = true
		p := captcha.Defaults()
		p.Expire = 2 * time.Minute
		c.Profiles["default"] = p
	})
	answers := captchatest.Record(pkg)
	app := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{pkg}}).Freeze()
	ctx := app.Context()
	key := issueKey(t, ctx, "default")
	assertKeyCheck(t, ctx, key, answers.AnswerFor(t, key), "default", captcha.Passed)
	assertKeyCheck(t, ctx, key, "wrong", "default", captcha.Missing)
	assertKeyCheck(t, ctx, "invalid key", "wrong", "default", captcha.Missing)

	mini := issueKey(t, ctx, "mini")
	assertKeyCheck(t, ctx, mini, "wrong", "default", captcha.ProfileMismatch)

	key = issueKey(t, ctx, "default")
	slot := "captcha:k:" + key
	record := cachedRecord[challenge.Record](t, ctx, slot)
	expired := record
	expired.Deadline = date.Now(ctx).UnixMilli()
	if err := cache.From(ctx).Put(ctx, slot, expired, time.Minute); err != nil {
		t.Fatal(err)
	}
	assertKeyCheck(t, ctx, key, "wrong", "default", captcha.Expired)
	if err := cache.From(ctx).Put(ctx, slot, "bad record", time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := pkg.CheckKeyed(ctx, key, "wrong", "default"); err == nil || !strings.Contains(err.Error(), "decoding a record") {
		t.Fatalf("check returned %v, want a record decode error", err)
	}
	if err := cache.From(ctx).Put(ctx, slot, record, 2*time.Minute); err != nil {
		t.Fatal(err)
	}
	assertKeyCheck(t, ctx, key, "wrong", "default", captcha.Wrong)

	// A full bucket refuses even a check that would find a corrupt record.
	corrupt := issueKey(t, ctx, "default")
	if err := cache.From(ctx).Put(ctx, "captcha:k:"+corrupt, "bad record", time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := pkg.CheckKeyed(ctx, corrupt, "wrong", "default"); !errors.Is(err, captcha.ErrTooManyFailures) {
		t.Fatalf("check returned %v, want ErrTooManyFailures before the record read", err)
	}
	app.Travel(time.Minute)
	assertKeyCheck(t, ctx, key, "wrong", "default", captcha.Exhausted)
	fresh := issueKey(t, ctx, "default")
	assertKeyCheck(t, ctx, fresh, "wrong", "default", captcha.Wrong)
}

func TestProductionWarnsAboutProcessLocalThrottles(t *testing.T) {
	for _, tc := range []struct {
		name    string
		env     config.Environment
		store   cache.Store
		enabled bool
		want    bool
	}{
		{"production_memory", config.Production, cache.NewMemoryStore(), true, true},
		{"testing_memory", config.Testing, cache.NewMemoryStore(), true, false},
		{"production_disabled", config.Production, cache.NewMemoryStore(), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
			t.Cleanup(func() { slog.SetDefault(old) })

			pkg := newTestCaptcha(func(c *captcha.Config) {
				c.SingleProcess = true
				if !tc.enabled {
					c.Throttle, c.Failures = 0, 0
				}
			})
			client := laraveltest.New(t, laravel.Options{
				Packages: []laravel.Package{pkg},
				Cache:    tc.store,
			}, laraveltest.Env(map[string]string{"APP_ENV": string(tc.env)}))

			issueKey(t, client.Context(), "default")
			issueKey(t, client.Context(), "default")
			want := 0
			if tc.want {
				want = 1
			}
			if got := strings.Count(log.String(), "captcha: rate limits use a process-local cache"); got != want {
				t.Fatalf("got %d process-local rate-limit warnings, want %d; log: %s", got, want, &log)
			}
			if tc.want && !strings.Contains(log.String(), "level=WARN") {
				t.Fatal("expected a warning-level message")
			}
		})
	}
}
