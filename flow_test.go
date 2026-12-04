package captcha_test

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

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

// ContactForm is a contact form reduced to two fields.
type ContactForm struct {
	Message string `json:"message"`
	Captcha string `json:"captcha"`
}

func (f *ContactForm) Rules(r *web.Request) (validation.Rules, error) {
	return validation.For(f,
		rule.Field(&f.Message, rule.Required),
		rule.Field(&f.Captcha,
			rule.Required.Message("Please enter the security code."),
			rule.Message(captcha.Rule(r).Profile("contact"), "The security code is incorrect."),
		).Label("security code"),
	), nil
}

// KeyedForm is an API form with a keyed challenge.
type KeyedForm struct {
	Captcha    string `json:"captcha"`
	CaptchaKey string `json:"captcha_key"`
}

func (f *KeyedForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Captcha, rule.Required, captcha.Keyed()))
}

func newApp(t *testing.T, with ...laraveltest.Option) (*laraveltest.Client, *captchatest.Recorder) {
	t.Helper()
	pkg := newTestCaptcha(func(cfg *captcha.Config) {
		contact := captcha.Defaults()
		contact.Length, contact.Width, contact.Height = 5, 180, 54
		cfg.Profiles["contact"] = contact
	})
	rec := captchatest.Record(pkg)
	with = append([]laraveltest.Option{laraveltest.Env(map[string]string{
		"CACHE_STORE":            "memory",
		"CAPTCHA_SINGLE_PROCESS": "true",
	})}, with...)
	client := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{pkg},
		Routes: laravel.Routes{
			Web: func(route *routing.Router, _ *config.Config) {
				route.Get("/contact", func(r *web.Request) *web.Response { return web.Text("form") })
				route.Post("/contact", func(r *web.Request) *web.Response {
					if _, err := r.Validate[ContactForm](); err != nil {
						return web.Fail(err)
					}

					return web.Text("sent")
				})
			},
			API: func(route *routing.Router, _ *config.Config) {
				route.Post("/keyed", func(r *web.Request) *web.Response {
					if _, err := r.Validate[KeyedForm](); err != nil {
						return web.Fail(err)
					}

					return web.Text("ok")
				})
			},
		},
	}, with...)

	return client, rec
}

func form(message, answer string) url.Values {
	return url.Values{"message": {message}, "captcha": {answer}}
}

func TestContactFormFlow(t *testing.T) {
	client, rec := newApp(t)
	client.Get("/contact").AssertOK()

	client.Get("/captcha/contact").AssertOK().
		AssertHeader("Content-Type", "image/jpeg").
		AssertHeader("Content-Disposition", `inline; filename="image.jpg"`).
		AssertHeader("Cache-Control", "no-store").
		AssertSessionPresent("captcha")
	answer := rec.Answer(t, "contact")

	// A wrong answer fails with the profile's message and doesn't flash the answer.
	client.From("/contact").Post("/contact", form("hello", "wrong")).
		AssertRedirect("/contact").
		AssertInvalidMessage("captcha", "The security code is incorrect.").
		AssertSessionHasInput("message", "hello").
		AssertSessionMissingInput("captcha")

	// One attempt, as upstream: the right answer now fails too.
	client.From("/contact").Post("/contact", form("hello", answer)).AssertInvalid("captcha")

	// A fresh image; another field fails, so the captcha is used up and a new
	// image is needed (as in PHP).
	client.Get("/captcha/contact").AssertOK()
	answer = rec.Answer(t, "contact")
	client.From("/contact").Post("/contact", form("", strings.ToUpper(answer))).AssertInvalid("message").AssertValid("captcha")
	client.From("/contact").Post("/contact", form("hello", answer)).AssertInvalid("captcha")

	// A fresh image, answered case-insensitively, passes once.
	client.Get("/captcha/contact").AssertOK()
	answer = rec.Answer(t, "contact")
	client.From("/contact").Post("/contact", form("hello", " "+strings.ToUpper(answer)+" ")).AssertOK().AssertSee("sent")
	client.From("/contact").Post("/contact", form("hello", answer)).AssertInvalid("captcha")
}

func TestMissingCaptchaFailsWithItsOwnMessage(t *testing.T) {
	client, _ := newApp(t)
	client.Get("/captcha/contact").AssertOK()
	client.From("/contact").Post("/contact", form("hello", "")).
		AssertInvalidMessage("captcha", "Please enter the security code.")
}

func TestLatestImageWins(t *testing.T) {
	client, rec := newApp(t)
	client.Get("/captcha/contact").AssertOK()
	first := rec.Answer(t, "contact")
	client.Get("/captcha/contact").AssertOK()
	second := rec.Answer(t, "contact")
	if first == second {
		t.Skip("two random answers matched")
	}
	client.From("/contact").Post("/contact", form("hello", first)).AssertInvalid("captcha")
}

func TestProfileBinding(t *testing.T) {
	client, rec := newApp(t)
	// A "mini" challenge can't answer the "contact" form.
	client.Get("/captcha/mini").AssertOK()
	client.From("/contact").Post("/contact", form("hello", rec.Answer(t, "mini"))).AssertInvalid("captcha")
}

func TestUnknownProfileAndHead(t *testing.T) {
	client, _ := newApp(t)
	client.Get("/captcha/nope").AssertNotFound()
	client.Head("/captcha/contact").AssertOK().AssertHeader("Content-Type", "image/jpeg").AssertSessionMissing("captcha")
}

func TestKeyedFlow(t *testing.T) {
	client, rec := newApp(t)
	res := client.GetJSON("/captcha/api").AssertOK().
		AssertHeader("Cache-Control", "no-store").
		AssertJSONStructure([]string{"sensitive", "key", "img"}).
		AssertCookieMissing("laravel_session")
	var body struct {
		Key string `json:"key"`
		Img string `json:"img"`
	}
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(body.Img, "data:image/jpeg;base64,") || len(body.Key) != 22 {
		t.Fatalf("unexpected body: key %q, img %.30q", body.Key, body.Img)
	}
	answer := rec.AnswerFor(t, body.Key)

	client.PostJSON("/api/keyed", map[string]string{"captcha": "wrong", "captcha_key": body.Key}).AssertUnprocessable()
	client.PostJSON("/api/keyed", map[string]string{"captcha": answer, "captcha_key": body.Key}).AssertUnprocessable()

	res = client.GetJSON("/captcha/api/default").AssertOK()
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatal(err)
	}
	answer = rec.AnswerFor(t, body.Key)
	client.PostJSON("/api/keyed", map[string]string{"captcha": answer, "captcha_key": body.Key}).AssertOK()
	client.PostJSON("/api/keyed", map[string]string{"captcha": answer, "captcha_key": body.Key}).AssertUnprocessable()
	client.PostJSON("/api/keyed", map[string]string{"captcha": answer}).AssertUnprocessable()
}

func TestDisable(t *testing.T) {
	client, _ := newApp(t, captchatest.Disable())
	client.Get("/captcha/contact").AssertNotFound()
	client.From("/contact").Post("/contact", form("hello", "anything")).AssertOK()
}

func TestIssuanceLimit(t *testing.T) {
	client, _ := newApp(t, laraveltest.Env(map[string]string{"CAPTCHA_THROTTLE": "3"}))
	for range 3 {
		client.Get("/captcha/contact").AssertOK()
	}
	client.Get("/captcha/contact").AssertTooManyRequests()
	client.GetJSON("/captcha/api").AssertTooManyRequests()
}

func TestStoreChecks(t *testing.T) {
	for store, want := range map[string]string{
		"discard":  "keeps nothing",
		"failover": "different backend",
		"memory":   "isn't shared",
	} {
		_, err := laravel.New(laravel.Options{
			Config:   laraveltest.Config(),
			Env:      config.NewEnv(map[string]string{"CAPTCHA_STORE": store}),
			Packages: []laravel.Package{captcha.New()},
		})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("CAPTCHA_STORE=%s: got %v, want an error about %q", store, err, want)
		}
	}
}
