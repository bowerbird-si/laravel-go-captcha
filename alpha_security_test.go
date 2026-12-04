package captcha_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	captcha "github.com/bowerbird-si/laravel-go-captcha"
	"github.com/bowerbird-si/laravel-go-captcha/captchatest"
	"github.com/bowerbird-si/laravel-go-captcha/internal/challenge"
)

type customCache struct{ cache.Store }

func TestProductionCacheTrustUsesResolvedType(t *testing.T) {
	for _, tc := range []struct {
		name, defaultName, chosen string
		store                     cache.Store
		named                     map[string]cache.Store
		singleProcess, trust      bool
		want                      string
	}{
		{name: "redis override", defaultName: "redis", store: customCache{cache.NewMemoryStore()}, want: "TrustStore"},
		{name: "database override", defaultName: "database", chosen: "database", store: customCache{cache.NewMemoryStore()}, want: "TrustStore"},
		{name: "trusted override", defaultName: "redis", store: customCache{cache.NewMemoryStore()}, trust: true},
		{name: "named memory", chosen: "alternate", named: map[string]cache.Store{"alternate": cache.NewMemoryStore()}, singleProcess: true},
		{name: "unapproved memory", chosen: "alternate", named: map[string]cache.Store{"alternate": cache.NewMemoryStore()}, trust: true, want: "CAPTCHA_SINGLE_PROCESS"},
		{name: "unresolved", chosen: "unresolved-cache", trust: true, want: "cannot resolve CAPTCHA_STORE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := laraveltest.Config()
			cfg.App.Env = config.Production
			if tc.defaultName != "" {
				cfg.Cache.Store = tc.defaultName
			}
			app, err := laravel.New(laravel.Options{
				Config: cfg, Cache: tc.store, CacheStores: tc.named,
				Packages: []laravel.Package{newTestCaptcha(func(c *captcha.Config) {
					c.Store, c.SingleProcess, c.TrustStore = tc.chosen, tc.singleProcess, tc.trust
				})},
			})
			if app != nil {
				defer app.Close()
			}
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("boot = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestProductionSQLiteCache(t *testing.T) {
	t.Run("configured file identity", testProductionSQLiteCacheFileIdentity)
	t.Run("injected store requires trust", testProductionSQLiteInjectedDatabaseStoreRequiresTrust)
}

func testProductionSQLiteCacheFileIdentity(t *testing.T) {
	dir := t.TempDir()
	appFile := filepath.Join(dir, "app.db")
	for _, tc := range []struct{ name, cacheURL, want string }{
		{"default connection", "", "different file"},
		{"named connection to the same file", "sqlite://" + appFile + "?mode=rwc", "different file"},
		{"memory", "sqlite::memory:", "in-memory"},
		{"distinct file", "sqlite:" + filepath.Join(dir, "cache.db"), ""},
		{"unlinked file", "sqlite:" + filepath.Join(dir, "unlinked.db"), "SQLite database file identity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := laraveltest.Config()
			cfg.App.Env = config.Production
			cfg.App.BasePath = dir
			cfg.Database.URL = "sqlite:app.db"
			cfg.Cache.Store = "database"
			if tc.cacheURL != "" {
				cfg.Cache.Connection = "captcha"
				cfg.Database.Connections = map[string]config.Connection{"captcha": {URL: tc.cacheURL}}
			}
			options := laravel.Options{
				Config: cfg, Drivers: []db.Driver{sqlite.Driver},
				Packages: []laravel.Package{newTestCaptcha(func(c *captcha.Config) { c.TrustStore = true })},
			}
			if tc.name == "unlinked file" {
				options.QueryListener = func(_ context.Context, event db.ExecutedQuery) {
					if strings.EqualFold(event.SQL, "PRAGMA database_list") {
						if err := os.Remove(filepath.Join(dir, "unlinked.db")); err != nil && !errors.Is(err, os.ErrNotExist) {
							t.Error(err)
						}
					}
				}
			}
			app, err := laravel.New(options)
			if app != nil {
				defer app.Close()
			}
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("boot = %v, want %q", err, tc.want)
			}
		})
	}
}

func testProductionSQLiteInjectedDatabaseStoreRequiresTrust(t *testing.T) {
	conn, err := db.Open(db.Config{URL: "sqlite::memory:"}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	for _, trust := range []bool{false, true} {
		dir := t.TempDir()
		cfg := laraveltest.Config()
		cfg.App.Env = config.Production
		cfg.App.BasePath = dir
		cfg.Database.URL = "sqlite:app.db"
		cfg.Database.Connections = map[string]config.Connection{"captcha": {URL: "sqlite:" + filepath.Join(dir, "cache.db")}}
		cfg.Cache.Store, cfg.Cache.Connection = "database", "captcha"
		app, err := laravel.New(laravel.Options{
			Config: cfg, Drivers: []db.Driver{sqlite.Driver},
			Cache:    cache.NewDatabaseStore(conn, "cache", conn, "cache_locks"),
			Packages: []laravel.Package{newTestCaptcha(func(c *captcha.Config) { c.TrustStore = trust })},
		})
		if app != nil {
			app.Close()
		}
		if trust && err != nil || !trust && (err == nil || !strings.Contains(err.Error(), "TrustStore")) {
			t.Fatalf("boot with TrustStore=%v returned %v", trust, err)
		}
	}
}

var errQuotaStore = errors.New("test store connection lost")

type faultingQuotaStore struct {
	cache.Store
	swapFault, refundFault bool
	cancel                 context.CancelFunc
	reserves, refunds      int
}

func (s *faultingQuotaStore) CompareAndSwap(ctx context.Context, key string, old, value []byte, ttl time.Duration) (bool, error) {
	swapped, err := s.Store.CompareAndSwap(ctx, key, old, value, ttl)
	if strings.Contains(key, "captcha:k:") && old != nil && swapped && err == nil {
		if s.cancel != nil {
			s.cancel()
		}
		if s.swapFault {
			return false, errQuotaStore
		}
	}
	return swapped, err
}

func (s *faultingQuotaStore) Increment(ctx context.Context, key string, by int64) (int64, bool, error) {
	total, ok, err := s.Store.Increment(ctx, key, by)
	if strings.Contains(key, "captcha:fail:") {
		if by == 1 {
			s.reserves++
		} else if by == -1 {
			s.refunds++
			if s.refundFault {
				return 0, false, errQuotaStore
			}
		}
	}
	return total, ok, err
}

func quotaApp(t *testing.T, s *faultingQuotaStore) (*laraveltest.Client, *captchatest.Recorder) {
	t.Helper()
	pkg := newTestCaptcha(func(c *captcha.Config) {
		c.TrustStore, c.Throttle, c.Failures = true, 0, 1
	})
	rec := captchatest.Record(pkg)
	return laraveltest.New(t, laravel.Options{Cache: s, Packages: []laravel.Package{pkg}}).FreezeSecond(), rec
}

func TestFailureQuotaKeepsReservationAfterSwapError(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		name := "lost acknowledgment"
		if cancel {
			name = "canceled after committed pass"
		}
		t.Run(name, func(t *testing.T) {
			store := &faultingQuotaStore{Store: cache.NewMemoryStore(), swapFault: !cancel}
			app, rec := quotaApp(t, store)
			ctx := app.Context()
			key := issueKey(t, ctx, "")
			second := issueKey(t, ctx, "")
			pkg := captcha.From(ctx)
			checkCtx := ctx
			want := errQuotaStore
			if cancel {
				checkCtx, store.cancel = context.WithCancel(ctx)
				defer store.cancel()
				want = context.Canceled
			}
			v, err := pkg.CheckKeyed(checkCtx, key, rec.AnswerFor(t, key), "")
			if v.Kind == captcha.Passed || !errors.Is(err, want) || store.refunds != 0 {
				t.Fatalf("check = %+v, %v, refunds = %d", v, err, store.refunds)
			}
			if _, err := pkg.CheckKeyed(ctx, second, rec.AnswerFor(t, second), ""); !errors.Is(err, captcha.ErrTooManyFailures) {
				t.Fatalf("second check = %v, want quota rejection", err)
			}
			if store.refunds != 1 {
				t.Fatalf("refunded the rejected reservation %d times, want one", store.refunds)
			}
		})
	}
}

func TestFailureQuotaRefundFaultAfterPassFailsClosed(t *testing.T) {
	store := &faultingQuotaStore{Store: cache.NewMemoryStore(), refundFault: true}
	app, rec := quotaApp(t, store)
	ctx := app.Context()
	key := issueKey(t, ctx, "")
	pkg := captcha.From(ctx)
	v, err := pkg.CheckKeyed(ctx, key, rec.AnswerFor(t, key), "")
	if v.Kind == captcha.Passed || !errors.Is(err, errQuotaStore) || store.refunds != 1 {
		t.Fatalf("check = %+v, %v, refunds = %d; want one refund and a store error", v, err, store.refunds)
	}
}

func TestUnknownProfileDoesNotReserveFailureQuota(t *testing.T) {
	store := &faultingQuotaStore{Store: cache.NewMemoryStore()}
	app, _ := quotaApp(t, store)
	ctx := app.Context()
	if _, err := captcha.From(ctx).CheckKeyed(ctx, "anything", "", "unknown"); !errors.Is(err, captcha.ErrUnknownProfile) {
		t.Fatalf("check returned %v, want ErrUnknownProfile", err)
	}
	if store.reserves != 0 || store.refunds != 0 {
		t.Fatalf("unknown profile made %d reservations and %d refunds", store.reserves, store.refunds)
	}
}

func TestHTTPAnswerValidation(t *testing.T) {
	t.Run("raw length before trimming", testHTTPRulesLimitAnswersBeforeTrimming)
	t.Run("non-string answers count as wrong", testHTTPRulesRejectNonStringAnswersAndCountAttempts)
	t.Run("body is independent of query", testHTTPRulesUseBodyEvenWhenQueryHasInvalidCaptcha)
}

func testHTTPRulesLimitAnswersBeforeTrimming(t *testing.T) {
	app, rec := newApp(t)
	for _, size := range []int{257, 256} {
		app.Get("/captcha/contact").AssertOK()
		answer := rec.Answer(t, "contact")
		value := strings.Repeat(" ", size-len(answer)) + answer
		res := app.From("/contact").Post("/contact", form("hello", value))
		if size > 256 {
			res.AssertInvalid("captcha")
			app.From("/contact").Post("/contact", form("hello", answer)).AssertInvalid("captcha")
		} else {
			res.AssertOK()
		}

		key := responseKey(t, app.GetJSON("/captcha/api").AssertOK())
		answer = rec.AnswerFor(t, key)
		value = strings.Repeat(" ", size-len(answer)) + answer
		res = submitKeyed(app, key, value)
		if size > 256 {
			res.AssertUnprocessable().AssertInvalid("captcha")
			submitKeyed(app, key, answer).AssertUnprocessable()
		} else {
			res.AssertOK()
		}
	}

	key := responseKey(t, app.GetJSON("/captcha/api").AssertOK())
	answer := rec.AnswerFor(t, key)
	submitKeyed(app, " "+key, answer).AssertUnprocessable()
	submitKeyed(app, key, answer).AssertOK()
}

func testHTTPRulesRejectNonStringAnswersAndCountAttempts(t *testing.T) {
	type payload struct {
		Answer any    `json:"captcha"`
		Key    string `json:"captcha_key"`
	}
	for name, value := range map[string]any{
		"number":  json.Number("1." + strings.Repeat("0", 256)),
		"boolean": true,
		"array":   []string{"1"},
		"object":  map[string]string{"value": "1"},
	} {
		t.Run(name, func(t *testing.T) {
			pkg := newTestCaptcha(func(c *captcha.Config) {
				c.SingleProcess = true
				c.Failures = 1
				p := c.Profiles["default"]
				p.Characters, p.Length = []string{"1"}, 1
				p.Attempts, p.Expire = 2, 2*time.Minute
				c.Profiles["default"] = p
			})
			app := laraveltest.New(t, laravel.Options{
				Packages: []laravel.Package{pkg},
				Routes: laravel.Routes{API: func(route *routing.Router, _ *config.Config) {
					route.Post("/check", func(r *web.Request) *web.Response {
						var form payload
						if err := r.ValidateInto(&form, rule.Field(&form.Answer, captcha.Keyed())); err != nil {
							return web.Fail(err)
						}
						return web.Text("ok")
					})
				}},
			}).FreezeSecond()
			key := issueKey(t, app.Context(), "")
			app.PostJSON("/api/check", payload{Answer: value, Key: key}).AssertUnprocessable().
				AssertInvalidMessage("captcha", "The captcha is incorrect.")
			record := cachedRecord[challenge.Record](t, app.Context(), "captcha:k:"+key)
			if record.Used != 1 {
				t.Fatalf("malformed answer used %d attempts, want 1", record.Used)
			}
			app.PostJSON("/api/check", payload{Answer: "1", Key: key}).AssertUnprocessable().
				AssertInvalidMessage("captcha", "Too many wrong answers. Please try again in a minute.")
			app.Travel(time.Minute)
			app.PostJSON("/api/check", payload{Answer: "1", Key: key}).AssertOK()
		})
	}
}

func testHTTPRulesUseBodyEvenWhenQueryHasInvalidCaptcha(t *testing.T) {
	pkg := newTestCaptcha(func(c *captcha.Config) { c.SingleProcess = true })
	rec := captchatest.Record(pkg)
	app := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{pkg},
		Routes: laravel.Routes{API: func(route *routing.Router, _ *config.Config) {
			route.Post("/check", func(r *web.Request) *web.Response {
				var query struct {
					Page string `json:"page"`
				}
				if err := r.QueryInto(&query); err != nil {
					return web.Fail(err)
				}
				if _, err := r.Validate[KeyedForm](); err != nil {
					return web.Fail(err)
				}
				return web.Text("ok")
			})
		}},
	})
	key := issueKey(t, app.Context(), "")
	answer := rec.AnswerFor(t, key)
	query := url.Values{
		"page":        {"1"},
		"captcha":     {strings.Repeat(" ", 257) + answer},
		"captcha_key": {" " + key},
	}
	app.PostJSON("/api/check?"+query.Encode(), map[string]string{"captcha": answer, "captcha_key": key}).AssertOK()
}

type challengeRow struct {
	Code    string `json:"code"`
	Key     string `json:"verification_key"`
	Message string `json:"message"`
}

func (row *challengeRow) Rules() validation.Rules {
	return validation.For(row,
		rule.Field(&row.Code, captcha.Keyed()),
		rule.Field(&row.Message, rule.Required),
	)
}

type nestedChallengeForm struct {
	Rows []challengeRow `json:"rows"`
}

func TestNestedCaptchaFieldsAreNotFlashed(t *testing.T) {
	t.Run("after rule evaluation", testNestedCaptchaFieldsAreNotFlashed)
	t.Run("when rule is skipped", testNestedCaptchaFieldsAreNotFlashedWhenRuleIsSkipped)
}

func testNestedCaptchaFieldsAreNotFlashed(t *testing.T) {
	pkg := newTestCaptcha(func(c *captcha.Config) {
		c.SingleProcess = true
		c.KeyField = "verification_key"
	})
	rec := captchatest.Record(pkg)
	app := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{pkg},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Post("/nested", func(r *web.Request) *web.Response {
				if _, err := r.Validate[nestedChallengeForm](); err != nil {
					return web.Fail(err)
				}
				return web.Text("ok")
			})
		}},
	})
	key := issueKey(t, app.Context(), "")
	data := url.Values{
		"rows[0][code]":             {rec.AnswerFor(t, key)},
		"rows[0][verification_key]": {key},
		"rows[1][code]":             {"incorrect"},
		"rows[1][verification_key]": {"unused-secret"},
		"rows[1][message]":          {"keep me"},
	}
	app.From("/").Post("/nested", data).AssertRedirect("/").
		AssertInvalid("rows.0.message", "rows.1.code").
		AssertValid("rows.0.code").
		AssertSessionHasInput("rows.1.message", "keep me").
		AssertSessionMissingInput("rows.0.code").
		AssertSessionMissingInput("rows.0.verification_key").
		AssertSessionMissingInput("rows.1.code").
		AssertSessionMissingInput("rows.1.verification_key")
}

type skippedCaptchaRow struct {
	Code    string `json:"code"`
	Key     string `json:"verification_key"`
	Message string `json:"message"`
}

func (row *skippedCaptchaRow) Rules() validation.Rules {
	return validation.For(row,
		rule.Field(&row.Code, rule.Bail, rule.Min(100), captcha.Keyed()),
	)
}

func testNestedCaptchaFieldsAreNotFlashedWhenRuleIsSkipped(t *testing.T) {
	pkg := newTestCaptcha(func(c *captcha.Config) {
		c.SingleProcess = true
		c.Field, c.KeyField = "code", "verification_key"
	})
	type input struct {
		Code    string              `json:"code"`
		Key     string              `json:"verification_key"`
		Contact skippedCaptchaRow   `json:"contact"`
		Rows    []skippedCaptchaRow `json:"rows"`
	}
	app := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{pkg},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/", func(r *web.Request) *web.Response { return web.Text("form") })
			route.Post("/nested", func(r *web.Request) *web.Response {
				if _, err := r.Validate[input](); err != nil {
					return web.Fail(err)
				}
				return web.Text("ok")
			})
		}},
	})
	data := url.Values{
		"code":                      {"root-secret"},
		"verification_key":          {"root-key"},
		"contact[code]":             {"bail-secret"},
		"contact[verification_key]": {"bail-key"},
		"contact[message]":          {"contact message"},
		"rows[0][code][part]":       {"binding-secret"},
		"rows[0][verification_key]": {"binding-key"},
		"rows[0][message]":          {"row message"},
	}
	res := app.From("/").Post("/nested", data).AssertRedirect("/").
		AssertInvalidMessage("contact.code", "The contact.code field must be at least 100 characters.").
		AssertInvalid("rows.0.code").
		AssertSessionHasInput("contact.message", "contact message").
		AssertSessionHasInput("rows.0.message", "row message")
	for _, prefix := range []string{"", "contact.", "rows.0."} {
		res.AssertSessionMissingInput(prefix + "code")
		res.AssertSessionMissingInput(prefix + "verification_key")
	}
}

func TestCookieSessionRecoversMarkerLostToOverlappingRequest(t *testing.T) {
	started := make(chan struct{})
	resume := make(chan struct{})
	app, rec := newApp(t, laraveltest.Env(map[string]string{"SESSION_DRIVER": "cookie"}),
		laraveltest.OptionFunc(func(_ testing.TB, o *laravel.Options) {
			webRoutes := o.Routes.Web
			o.Routes.Web = func(route *routing.Router, cfg *config.Config) {
				webRoutes(route, cfg)
				route.Get("/unrelated", func(r *web.Request) *web.Response {
					close(started)
					<-resume
					return web.Text("ok")
				})
			}
		}))
	app.Get("/contact").AssertOK()
	done := make(chan int, 1)
	go func() { done <- app.Get("/unrelated").Status }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(resume)
		t.Fatal("overlapping request did not start")
	}
	image := app.Get("/captcha/contact")
	close(resume)
	if got := <-done; got != http.StatusOK {
		t.Fatalf("overlapping request returned %d", got)
	}
	image.AssertOK().AssertSessionPresent("captcha")
	app.From("/contact").Post("/contact", form("hello", rec.Answer(t, "contact"))).AssertOK()
}

func TestOldCookieGenerationStillFails(t *testing.T) {
	app, rec := newApp(t, laraveltest.Env(map[string]string{"SESSION_DRIVER": "cookie"}))
	first := app.Get("/captcha/contact").AssertOK().Cookie("laravel_session")
	if first == nil {
		t.Fatal("image did not set a session cookie")
	}
	app.Get("/captcha/contact").AssertOK()
	answer := rec.Answer(t, "contact")
	stale := app.WithCookie(first.Name, first.Value)
	stale.From("/contact").Post("/contact", form("hello", answer)).AssertInvalid("captcha").
		AssertSessionPresent("captcha")
	stale.From("/contact").Post("/contact", form("hello", answer)).AssertInvalid("captcha")
}

func assertMathProfileRequiresOneToThreeAttempts(t *testing.T) {
	t.Helper()
	for _, attempts := range []int{captcha.Unlimited, 4, 3} {
		pkg := newTestCaptcha(func(c *captcha.Config) {
			c.SingleProcess = true
			p := captcha.Defaults()
			p.Math, p.Attempts = true, attempts
			c.Profiles["arithmetic"] = p
		})
		app, err := laravel.New(laravel.Options{
			Config: laraveltest.Config(), Packages: []laravel.Package{pkg},
		})
		if app != nil {
			app.Close()
		}
		if attempts == 3 && err != nil {
			t.Fatalf("boot with 3 attempts: %v", err)
		}
		if attempts != 3 && (err == nil || !strings.Contains(err.Error(), `profile "arithmetic": Math requires 1 to 3 attempts`)) {
			t.Fatalf("boot with %d attempts = %v, want the profile's limit error", attempts, err)
		}
	}
}

func TestDisabledCaptchaNeedsNoStoreOrRenderer(t *testing.T) {
	pkg := captcha.New(func(c *captcha.Config) {
		c.Store = "missing"
		c.Fonts = []string{"missing-font.ttf"}
	})
	app := laraveltest.New(t, laravel.Options{
		Cache:    cache.DiscardStore{},
		Packages: []laravel.Package{pkg},
		Routes: laravel.Routes{
			API: securityKeyedRoutes,
			Web: func(route *routing.Router, _ *config.Config) {
				route.Get("/direct-image", func(r *web.Request) *web.Response { return captcha.Image(r, "") })
				route.Post("/contact", func(r *web.Request) *web.Response {
					if _, err := r.Validate[ContactForm](); err != nil {
						return web.Fail(err)
					}
					return web.Text("sent")
				})
			},
		},
	}, captchatest.Disable())
	app.Get("/captcha").AssertNotFound()
	app.Get("/direct-image").AssertNotFound()
	app.From("/").Post("/contact", form("hello", "anything")).AssertOK()
	submitKeyed(app, "not a key", "anything").AssertOK()
	if _, err := captcha.Issue(app.Context(), ""); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("disabled issue error = %v", err)
	}
	if ok, err := captcha.CheckKey(app.Context(), "", "", ""); ok || err != nil {
		t.Fatalf("disabled direct check = %v, %v", ok, err)
	}
}

type rendererFunc func(context.Context, string, captcha.Profile, []string) ([]byte, error)

func (f rendererFunc) Render(ctx context.Context, name string, p captcha.Profile, text []string) ([]byte, error) {
	return f(ctx, name, p, text)
}

func TestCustomRendererRejectsInvalidJPEG(t *testing.T) {
	for _, name := range []string{"wrong format", "incomplete header", "wrong width", "wrong height"} {
		t.Run(name, func(t *testing.T) {
			pkg := captcha.New(func(c *captcha.Config) {
				c.SingleProcess = true
				c.Fonts = []string{"missing-font.ttf"}
				c.Renderer = rendererFunc(func(ctx context.Context, profile string, p captcha.Profile, text []string) ([]byte, error) {
					if _, ok := ctx.Deadline(); !ok || profile != "mini" || p.Length != 3 || len(text) != 3 {
						t.Errorf("renderer received the wrong context or profile %q", profile)
					}
					switch name {
					case "wrong format":
						return []byte("not JPEG"), nil
					case "incomplete header":
						return []byte{0xff, 0xd8}, nil
					case "wrong width":
						p.Width++
					case "wrong height":
						p.Height++
					}
					return blankJPEG(p)
				})
			})
			app := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{pkg}})
			ctx, cancel := context.WithTimeout(app.Context(), time.Second)
			defer cancel()
			if ch, err := captcha.Issue(ctx, "mini"); err == nil || !strings.Contains(err.Error(), "JPEG") || ch.Key != "" {
				t.Fatalf("invalid JPEG returned key %q, err %v", ch.Key, err)
			}
		})
	}
}

func blankJPEG(p captcha.Profile) ([]byte, error) {
	var buf bytes.Buffer
	err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, p.Width, p.Height)), nil)
	return buf.Bytes(), err
}

func TestConfigReturnsDeepCopyOfRegistrationSnapshot(t *testing.T) {
	var configured *captcha.Config
	pkg := captcha.New(func(c *captcha.Config) {
		configured = c
		c.SingleProcess = true
		c.Characters = []string{"a"}
		c.Fonts, c.Backgrounds = []string{"font"}, []string{"background"}
		p := c.Profiles["default"]
		p.Characters = []string{"x"}
		p.FontColors = []string{"red"}
		p.Fonts, p.Backgrounds = []string{"profile-font"}, []string{"profile-background"}
		c.Profiles["default"] = p
		c.Renderer = rendererFunc(func(_ context.Context, _ string, p captcha.Profile, _ []string) ([]byte, error) {
			p.Characters[0] = "changed"
			return blankJPEG(p)
		})
	})
	app := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{pkg}})
	returned := pkg.Config()
	for _, c := range []*captcha.Config{configured, &returned} {
		c.Characters[0], c.Fonts[0], c.Backgrounds[0] = "changed", "changed", "changed"
		p := c.Profiles["default"]
		p.Characters[0], p.FontColors[0] = "changed", "changed"
		p.Fonts[0], p.Backgrounds[0] = "changed", "changed"
		delete(c.Profiles, "default")
	}
	issueKey(t, app.Context(), "")
	cfg := pkg.Config()
	p := cfg.Profiles["default"]
	if len(p.Characters) != 1 || p.Characters[0] != "x" || p.FontColors[0] != "red" ||
		p.Fonts[0] != "profile-font" || p.Backgrounds[0] != "profile-background" ||
		cfg.Characters[0] != "a" || cfg.Fonts[0] != "font" || cfg.Backgrounds[0] != "background" {
		t.Fatalf("config changed after registration: %+v", cfg)
	}
}
