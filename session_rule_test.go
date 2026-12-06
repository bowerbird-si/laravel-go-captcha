package captcha_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	captcha "github.com/bowerbird-si/laravel-go-captcha"
	"github.com/bowerbird-si/laravel-go-captcha/captchatest"
)

type sessionRuleForm struct {
	Message string `json:"message"`
	Captcha string `json:"captcha"`
}

func (f *sessionRuleForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Captcha, captcha.Session()))
}

type explicitSessionRuleForm struct {
	Captcha string `json:"captcha"`
}

func (f *explicitSessionRuleForm) Rules(r *web.Request) (validation.Rules, error) {
	return validation.For(f, rule.Field(&f.Captcha, captcha.Rule(r).FailClosedWhenDisabled())), nil
}

type strictKeyedRuleForm struct {
	Captcha    string `json:"captcha"`
	CaptchaKey string `json:"captcha_key"`
}

func (f *strictKeyedRuleForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Captcha, captcha.Keyed().FailClosedWhenDisabled()))
}

func validateRuleForm[T any](r *web.Request) *web.Response {
	if _, err := r.Validate[T](); err != nil {
		return web.Fail(err)
	}
	return web.Text("sent")
}

func sharedRuleHandler(challenge validation.Rule) web.Handler {
	return func(r *web.Request) *web.Response {
		f := botProtectedForm{challenge: challenge}
		if err := r.ValidateInto(&f); err != nil {
			return web.Fail(err)
		}
		return web.Text("sent")
	}
}

func newSessionRuleApp(t *testing.T, disabled, cookieSession bool) (*laraveltest.Client, *captchatest.Recorder) {
	t.Helper()
	session, err := challengeRule("captcha")
	if err != nil {
		t.Fatal(err)
	}
	keyed, err := challengeRule("keyed")
	if err != nil {
		t.Fatal(err)
	}
	pkg := newTestCaptcha(func(cfg *captcha.Config) { cfg.SingleProcess = true })
	rec := captchatest.Record(pkg)
	env := map[string]string{"CAPTCHA_DISABLE": "false"}
	if disabled {
		env["CAPTCHA_DISABLE"] = "true"
	}
	if cookieSession {
		env["SESSION_DRIVER"] = "cookie"
	}
	client := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{pkg},
		Routes: laravel.Routes{
			Web: func(route *routing.Router, _ *config.Config) {
				route.Get("/contact", func(r *web.Request) *web.Response { return web.Text("form") })
				route.Post("/contact", validateRuleForm[sessionRuleForm])
				route.Post("/expired-context", func(r *web.Request) *web.Response {
					// Add the deadline after captcha middleware attaches the
					// original request to the context.
					ctx, cancel := context.WithDeadline(r.Context(), time.Unix(1, 0))
					defer cancel()
					return validateRuleForm[sessionRuleForm](r.WithContext(ctx))
				})
				route.Post("/explicit", validateRuleForm[explicitSessionRuleForm])
				route.Post("/shared", sharedRuleHandler(session))
			},
			Bare: func(route *routing.Router, _ *config.Config) {
				route.Post("/bare/session", validateRuleForm[sessionRuleForm])
				route.Post("/bare/explicit", validateRuleForm[explicitSessionRuleForm])
				route.Post("/bare/keyed", validateRuleForm[strictKeyedRuleForm])
				route.Post("/bare/shared-session", sharedRuleHandler(session))
				route.Post("/bare/shared-keyed", sharedRuleHandler(keyed))
			},
		},
	}, laraveltest.Env(env))

	return client, rec
}

func TestSessionRuleFlow(t *testing.T) {
	client, rec := newSessionRuleApp(t, false, false)
	for _, tc := range []struct {
		name, answer string
	}{
		{name: "wrong", answer: "!"},
		{name: "blank", answer: "   "},
		{name: "missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client.Get("/captcha/default").AssertOK()
			body := form("hello", tc.answer)
			if tc.name == "missing" {
				body.Del("captcha")
			}
			client.From("/contact").Post("/contact", body).AssertRedirect("/contact").
				AssertInvalid("captcha").AssertSessionHasInput("message", "hello").
				AssertSessionMissingInput("captcha")
		})
	}
	client.Get("/captcha/default").AssertOK().AssertSessionPresent("captcha")
	answer := rec.Answer(t, "default")
	expired := client.PostJSON("/expired-context", map[string]string{"captcha": answer})
	if !errors.Is(expired.Cause, context.DeadlineExceeded) {
		t.Fatalf("validation with an expired context returned %v, want deadline exceeded", expired.Cause)
	}
	client.Post("/contact", form("hello", answer)).AssertOK().AssertSessionMissing("captcha")
	// Read the session on a later request to check that StartSession saved
	// the marker removal made through the request recovered from context.
	client.Get("/contact").AssertOK().AssertSessionMissing("captcha")
	client.PostJSON("/contact", map[string]string{"captcha": answer}).AssertUnprocessable().AssertInvalid("captcha")
	bare := client.PostJSON("/bare/session", map[string]string{"captcha": "anything"}).
		AssertStatus(http.StatusInternalServerError)
	err := bare.Cause
	if err == nil || !strings.Contains(err.Error(), "captcha.Session needs the web middleware group (StartSession)") {
		t.Fatalf("missing request error = %v", err)
	}
}

func TestSessionRuleRejectsStaleGeneration(t *testing.T) {
	client, rec := newSessionRuleApp(t, false, true)
	first := client.Get("/captcha/default").AssertOK().Cookie("laravel_session")
	if first == nil {
		t.Fatal("image did not set a session cookie")
	}
	client.Get("/captcha/default").AssertOK()
	answer := rec.Answer(t, "default")

	stale := client.NewBrowser()
	stale.WithCookie(first.Name, first.Value).From("/contact").Post("/contact", form("hello", answer)).
		AssertInvalid("captcha").AssertSessionPresent("captcha")
	// This request uses the cookie saved by StartSession after the failed check.
	stale.From("/contact").Post("/contact", form("hello", answer)).
		AssertInvalid("captcha").AssertSessionPresent("captcha")
	client.Post("/contact", form("hello", answer)).AssertOK().AssertSessionMissing("captcha")
}

func TestFailClosedRulesWithCaptchaEnabled(t *testing.T) {
	client, rec := newSessionRuleApp(t, false, false)
	client.Get("/captcha/default").AssertOK()
	client.PostJSON("/explicit", map[string]string{"captcha": rec.Answer(t, "default")}).AssertOK()
	key := responseKey(t, client.GetJSON("/captcha/api/default").AssertOK())
	client.PostJSON("/bare/keyed", map[string]string{"captcha": rec.AnswerFor(t, key), "captcha_key": key}).
		AssertOK().AssertCookieMissing("laravel_session")
}

func TestDisabledRulePolicy(t *testing.T) {
	client, _ := newSessionRuleApp(t, true, false)
	ctx := client.Context()
	plainSession := captcha.Session()
	plainExplicit := captcha.Rule(web.NewRequest(httptest.NewRequest(http.MethodPost, "/", nil)))
	plainKeyed := captcha.Keyed()
	for _, tc := range []struct {
		name   string
		plain  validation.Rule
		strict validation.Rule
	}{
		{"session", plainSession, plainSession.FailClosedWhenDisabled()},
		{"explicit session", plainExplicit, plainExplicit.FailClosedWhenDisabled()},
		{"keyed", plainKeyed, plainKeyed.FailClosedWhenDisabled()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, field := range []validation.Field{
				{Path: "captcha"},
				{Path: "captcha", Present: true, Value: "anything"},
			} {
				if err := tc.plain.Validate(ctx, field); err != nil {
					t.Fatalf("plain disabled rule rejected field: %v", err)
				}
				var failure *validation.Failure
				if err := tc.strict.Validate(ctx, field); !errors.As(err, &failure) || failure.Message != captcha.DefaultMessage {
					t.Fatalf("strict disabled rule error = %v, want the default validation message", err)
				}
			}
		})
	}
}

func TestFailClosedRulesWithCaptchaDisabled(t *testing.T) {
	client, _ := newSessionRuleApp(t, true, false)
	for path, field := range map[string]string{
		"/shared": "challenge", "/bare/shared-session": "challenge", "/bare/shared-keyed": "challenge",
		"/explicit": "captcha", "/bare/explicit": "captcha", "/bare/keyed": "captcha",
	} {
		client.PostJSON(path, map[string]string{field: "anything"}).AssertUnprocessable().AssertInvalid(field)
		client.PostJSON(path, map[string]string{}).AssertUnprocessable().AssertInvalid(field)
	}
	client.PostJSON("/contact", map[string]string{"captcha": "anything"}).AssertOK()
}

func TestCookbookBotProtection(t *testing.T) {
	client, rec := newSessionRuleApp(t, false, false)
	// The package still uses its default field name. The rule must scrub
	// the application's custom field even without a Config.Field override.
	client.Get("/captcha/default").AssertOK()
	client.From("/contact").Post("/shared", url.Values{"challenge": {"!"}, "message": {"hello"}}).
		AssertRedirect("/contact").AssertInvalid("challenge").
		AssertSessionHasInput("message", "hello").AssertSessionMissingInput("challenge")

	client.Get("/captcha/default").AssertOK()
	answer := rec.Answer(t, "default")
	client.PostJSON("/shared", map[string]string{"challenge": answer}).AssertOK()
	client.PostJSON("/shared", map[string]string{"challenge": answer}).AssertUnprocessable().AssertInvalid("challenge")

	key := responseKey(t, client.GetJSON("/captcha/api/default").AssertOK())
	keyed := map[string]string{"challenge": rec.AnswerFor(t, key), "captcha_key": key}
	client.PostJSON("/bare/shared-keyed", keyed).AssertOK()
	client.PostJSON("/bare/shared-keyed", keyed).AssertUnprocessable().AssertInvalid("challenge")
	if _, err := challengeRule("unknown"); err == nil {
		t.Fatal("unknown driver did not return a configuration error")
	}
}

func TestSharedFieldExcludedFromSessionFlashOnBindingError(t *testing.T) {
	session, err := challengeRule("captcha")
	if err != nil {
		t.Fatal(err)
	}
	pkg := newTestCaptcha(func(cfg *captcha.Config) {
		cfg.SingleProcess = true
		cfg.Field = "challenge"
	})
	client := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{pkg},
		Routes: laravel.Routes{
			Web: func(route *routing.Router, _ *config.Config) {
				route.Get("/contact", func(r *web.Request) *web.Response { return web.Text("form") })
				route.Post("/shared", sharedRuleHandler(session))
			},
		},
	})
	// A non-string JSON value fails struct binding before the captcha rule runs;
	// setting Config.Field (or web.Errors.DontFlash) still keeps it out of flashed input.
	client.From("/contact").
		WithHeader("Accept", "text/html").
		PostBody("/shared", "application/json", []byte(`{"challenge":["secret-value"],"message":"hello"}`)).
		AssertRedirect("/contact").
		AssertInvalid("challenge").
		AssertSessionHasInput("message", "hello").
		AssertSessionMissingInput("challenge")
}
