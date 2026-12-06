package captcha_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	captcha "github.com/bowerbird-si/laravel-go-captcha"
	"github.com/bowerbird-si/laravel-go-captcha/captchatest"
)

type cookbookContactForm struct {
	Message string `json:"message"`
	Captcha string `json:"captcha"`
}

func (f *cookbookContactForm) Rules() validation.Rules {
	return validation.For(
		f,
		rule.Field(&f.Captcha, rule.Required, captcha.Session().Profile("contact")),
	)
}

type cookbookKeyedForm struct {
	Captcha    string `json:"captcha"`
	CaptchaKey string `json:"captcha_key"`
}

func (f *cookbookKeyedForm) Rules() validation.Rules {
	return validation.For(
		f,
		rule.Field(&f.Captcha, rule.Required, captcha.Keyed()),
	)
}

func challengeRule(driver string) (validation.Rule, error) {
	switch driver {
	case "captcha":
		return captcha.Session().FailClosedWhenDisabled(), nil
	case "keyed":
		return captcha.Keyed().FailClosedWhenDisabled(), nil
	default:
		return nil, fmt.Errorf("unknown bot-protection driver %q", driver)
	}
}

type botProtectedForm struct {
	Message    string `json:"message"`
	Challenge  string `json:"challenge"`
	CaptchaKey string `json:"captcha_key"`
	challenge  validation.Rule
}

func (f *botProtectedForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Challenge, f.challenge))
}

func TestCookbookFlowsAndRecorder(t *testing.T) {
	pkg := captcha.New(func(cfg *captcha.Config) {
		cfg.SingleProcess = true
		contact := captcha.Defaults()
		contact.Length = 5
		contact.Width = 240
		contact.Height = 60
		contact.Attempts = 2
		cfg.Profiles["contact"] = contact
	})
	rec := captchatest.Record(pkg)

	app, err := laravel.New(laravel.Options{
		Config:   laraveltest.Config(),
		Packages: []laravel.Package{pkg},
		Views: fstest.MapFS{
			"contact.html": {Data: []byte(`<form method="post"><div data-captcha-field>{{captchaField .Captcha}}<button type="button" data-captcha-refresh>Refresh</button></div><input name="captcha"></form>`)},
		},
		Routes: laravel.Routes{
			Web: func(router *routing.Router, _ *config.Config) {
				router.Get("/contact", func(r *web.Request) *web.Response {
					ch, err := captcha.Issue(r, "default")
					if err != nil {
						return web.Fail(err)
					}
					return ch.NoStore(web.View("contact", struct{ Captcha captcha.Challenge }{ch}))
				})
				router.Post("/contact", func(r *web.Request) *web.Response {
					if _, err := r.Validate[cookbookContactForm](); err != nil {
						return web.Fail(err)
					}
					return web.Text("sent")
				})
			},
			Bare: func(router *routing.Router, _ *config.Config) {
				router.Post("/api/submit", func(r *web.Request) *web.Response {
					if _, err := r.Validate[cookbookKeyedForm](); err != nil {
						return web.Fail(err)
					}
					return web.JSON(map[string]bool{"ok": true})
				})
				router.Post("/api/direct", func(r *web.Request) *web.Response {
					verdict, err := captcha.From(r.Context()).CheckKeyed(
						r.Context(),
						r.FormValue("key"),
						r.FormValue("answer"),
						"contact",
					)
					switch {
					case errors.Is(err, captcha.ErrTooManyFailures):
						return web.Text("rate_limited")
					case errors.Is(err, captcha.ErrContended):
						return web.Text("retry_or_refresh")
					case err != nil:
						return web.Fail(err)
					}
					switch verdict.Kind {
					case captcha.Passed:
						return web.Text("ok")
					case captcha.Wrong:
						if verdict.Remaining == 0 {
							return web.Text("refresh_required")
						}
						return web.Text("try_again")
					default:
						return web.Text("refresh_required")
					}
				})
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	// Server-rendered keyed view with no-store
	page := httptest.NewRecorder()
	app.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/contact", nil))
	if page.Code != http.StatusOK || page.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("GET /contact status=%d cache-control=%q", page.Code, page.Header().Get("Cache-Control"))
	}
	if !strings.Contains(page.Body.String(), `name="captcha_key"`) {
		t.Fatalf("missing captcha_key input in %s", page.Body.String())
	}

	browser := webtest.New(t, app)
	browser.Get("/captcha/contact").AssertOK()
	browser.PostJSON("/contact", map[string]string{"captcha": rec.Answer(t, "contact")}).AssertOK()

	// Keyed API + captchatest.Record
	apiRes := httptest.NewRecorder()
	app.ServeHTTP(apiRes, httptest.NewRequest(http.MethodGet, "/captcha/api/default", nil))
	if apiRes.Code != http.StatusOK {
		t.Fatalf("GET /captcha/api/default status=%d", apiRes.Code)
	}
	var ch struct {
		Key string `json:"key"`
		Img string `json:"img"`
	}
	if err := json.Unmarshal(apiRes.Body.Bytes(), &ch); err != nil {
		t.Fatal(err)
	}
	answer := rec.AnswerFor(t, ch.Key)
	req := httptest.NewRequest(http.MethodPost, "/api/submit", strings.NewReader(
		fmt.Sprintf(`{"captcha":%q,"captcha_key":%q}`, answer, ch.Key),
	))
	req.Header.Set("Content-Type", "application/json")
	submitRes := httptest.NewRecorder()
	app.ServeHTTP(submitRes, req)
	if submitRes.Code != http.StatusOK {
		t.Fatalf("POST /api/submit status=%d body=%s", submitRes.Code, submitRes.Body.String())
	}

	// Direct CheckKeyed Verdict inspection (2 attempts on contact profile)
	contactRes := httptest.NewRecorder()
	app.ServeHTTP(contactRes, httptest.NewRequest(http.MethodGet, "/captcha/api/contact", nil))
	var contactCh struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(contactRes.Body.Bytes(), &contactCh); err != nil {
		t.Fatal(err)
	}
	contactAnswer := rec.AnswerFor(t, contactCh.Key)

	postDirect := func(ans string) string {
		r := httptest.NewRequest(http.MethodPost, "/api/direct", strings.NewReader("key="+contactCh.Key+"&answer="+ans))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		return strings.TrimSpace(w.Body.String())
	}
	if got := postDirect("wrong"); got != "try_again" {
		t.Fatalf("first wrong = %q, want try_again", got)
	}
	if got := postDirect(contactAnswer); got != "ok" {
		t.Fatalf("correct retry = %q, want ok", got)
	}
	if got := postDirect(contactAnswer); got != "refresh_required" {
		t.Fatalf("replay = %q, want refresh_required", got)
	}
}

func TestCookbookParsePHPConfig(t *testing.T) {
	// Register reads CAPTCHA_* before the callbacks run. The memory store
	// boots only with SingleProcess, so a recipe that dropped the environment
	// would fail laravel.New below.
	t.Setenv("CAPTCHA_SINGLE_PROCESS", "true")

	imported, err := captcha.ParsePHPConfig([]byte(`{
		"characters": "2346789abcdefghjmnpqrtuxyz",
		"default": { "length": 6, "width": 200, "height": 50, "quality": 90, "expire": 120 }
	}`))
	if err != nil {
		t.Fatalf("ParsePHPConfig failed: %v", err)
	}

	mathProfile := captcha.Defaults()
	mathProfile.Math = true
	mathProfile.Attempts = 2

	pkg := captcha.New(func(dst *captcha.Config) {
		dst.Characters = imported.Characters
		dst.Fonts = imported.Fonts
		dst.Backgrounds = imported.Backgrounds
		dst.Disable = dst.Disable || imported.Disable
		for name, profile := range imported.Profiles {
			dst.Profiles[name] = profile
		}
		dst.Profiles["quiz"] = mathProfile
	})

	app, err := laravel.New(laravel.Options{
		Config:   laraveltest.Config(),
		Packages: []laravel.Package{pkg},
	})
	if err != nil {
		t.Fatalf("boot with imported config: %v", err)
	}
	defer app.Close()

	for _, profile := range []string{"default", "quiz"} {
		res := httptest.NewRecorder()
		app.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/captcha/api/"+profile, nil))
		if res.Code != http.StatusOK {
			t.Fatalf("GET /captcha/api/%s status=%d body=%s", profile, res.Code, res.Body.String())
		}
	}
}
