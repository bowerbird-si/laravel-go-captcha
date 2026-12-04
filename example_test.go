package captcha_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing/fstest"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	captcha "github.com/bowerbird-si/laravel-go-captcha"
)

type exampleSessionForm struct {
	Captcha string `json:"captcha"`
}

// Rules matches PHP's required|captcha rule for the contact profile.
func (f *exampleSessionForm) Rules(r *web.Request) (validation.Rules, error) {
	return validation.For(f, rule.Field(&f.Captcha, rule.Required, captcha.Rule(r).Profile("contact"))), nil
}

// ExampleRule shows a session form using PHP's captcha_src and captcha rule.
func ExampleRule() {
	const form = `<form method="post">
		{{csrfField}}
		<img src="{{captchaSrc "contact"}}" alt="Security code">
		<label>Security code <input name="captcha" required></label>
		<button>Send</button>
	</form>`
	app := captchaExampleApp(form, laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
		route.Get("/contact", func(*web.Request) *web.Response { return web.View("form", nil) })
		route.Post("/contact", func(r *web.Request) *web.Response {
			if _, err := r.Validate[exampleSessionForm](); err != nil {
				return web.Fail(err)
			}
			return web.Text("sent")
		})
	}})
	defer app.Close()

	page := captchaExampleRequest(app, "GET", "/contact", "")
	fmt.Println(strings.Contains(page.Body.String(), "/captcha/contact?"))
	// Output: true
}

type exampleAPIForm struct {
	Captcha    string `json:"captcha"`
	CaptchaKey string `json:"captcha_key"`
}

// Rules matches PHP's required|captcha_api rule for the default profile.
func (f *exampleAPIForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Captcha, rule.Required, captcha.Keyed()))
}

// ExampleKeyed shows PHP's captcha_api flow. JSON clients get an image and a
// key from /captcha/api/default, then submit captcha and captcha_key.
func ExampleKeyed() {
	app := captchaExampleApp("", laravel.Routes{Bare: func(route *routing.Router, _ *config.Config) {
		route.Post("/submit", func(r *web.Request) *web.Response {
			if _, err := r.Validate[exampleAPIForm](); err != nil {
				return web.Fail(err)
			}
			return web.JSON(map[string]bool{"accepted": true})
		})
	}})
	defer app.Close()

	response := captchaExampleRequest(app, "GET", "/captcha/api/default", "")
	var challenge struct {
		Img string `json:"img"`
		Key string `json:"key"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &challenge); err != nil {
		panic(err)
	}
	fmt.Println(strings.HasPrefix(challenge.Img, "data:image/jpeg;base64,"))
	rejected := captchaExampleRequest(app, "POST", "/submit",
		fmt.Sprintf(`{"captcha":"wrong","captcha_key":%q}`, challenge.Key))
	fmt.Println(rejected.Code)
	// Output:
	// true
	// 422
}

// ExampleIssue shows PHP's Captcha::create in API mode with a server-rendered
// keyed form. To enable refresh, wrap captchaField and a button together in
// an element with data-captcha-field, add data-captcha-refresh to the
// type="button" button, and load {{vendorAsset "captcha" "refresh.js"}}.
func ExampleIssue() {
	const form = `<form method="post">
		{{csrfField}}
		{{captchaField .Captcha}}
		<label>Security code <input name="captcha" required></label>
		<button>Send</button>
	</form>`
	app := captchaExampleApp(form, laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
		route.Get("/contact", func(r *web.Request) *web.Response {
			ch, err := captcha.Issue(r, "default")
			if err != nil {
				return web.Fail(err)
			}
			return ch.NoStore(web.View("form", struct{ Captcha captcha.Challenge }{ch}))
		})
		route.Post("/contact", func(r *web.Request) *web.Response {
			if _, err := r.Validate[exampleAPIForm](); err != nil {
				return web.Fail(err)
			}
			return web.Text("sent")
		})
	}})
	defer app.Close()

	page := captchaExampleRequest(app, "GET", "/contact", "")
	fmt.Println(page.Header().Get("Cache-Control"))
	fmt.Println(strings.Contains(page.Body.String(), `name="captcha_key" value="`))
	// Output:
	// no-store
	// true
}

// ExampleCheck shows PHP's captcha_check and captcha_api_check in Go handlers.
func ExampleCheck() {
	app := captchaExampleApp("", laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
		route.Post("/session", func(r *web.Request) *web.Response {
			ok, err := captcha.Check(r, r.FormValue("captcha"), captcha.WithProfile("contact"))
			if err != nil {
				return web.Fail(err)
			}
			return web.JSON(ok)
		})
		route.Post("/keyed", func(r *web.Request) *web.Response {
			ok, err := captcha.CheckKey(r, r.FormValue("captcha_key"), r.FormValue("captcha"), "math")
			if err != nil {
				return web.Fail(err)
			}
			return web.JSON(ok)
		})
	}})
	defer app.Close()

	for _, path := range []string{"/session", "/keyed"} {
		response := captchaExampleRequest(app, "POST", path, "captcha=wrong")
		fmt.Println(strings.TrimSpace(response.Body.String()))
	}
	// Output:
	// false
	// false
}

// ExampleSrc shows PHP's captcha_src as an Inertia page prop.
func ExampleSrc() {
	app := captchaExampleApp("", laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
		route.Get("/contact", func(r *web.Request) *web.Response {
			return inertia.Render("Contact", inertia.Props{
				"captcha": map[string]string{"src": captcha.Src(r, "contact")},
			})
		}).Middleware(inertia.Middleware{})
	}})
	defer app.Close()

	request := httptest.NewRequest("GET", "https://example.test/contact", nil)
	request.Header.Set("X-Inertia", "true")
	response := httptest.NewRecorder()
	app.ServeHTTP(response, request)
	fmt.Println(strings.Contains(response.Body.String(), "https://example.test/captcha/contact?"))
	// Output: true
}

func captchaExampleApp(form string, routes laravel.Routes) *laravel.App {
	pkg := newTestCaptcha(func(c *captcha.Config) { c.Profiles["contact"] = captcha.Defaults() })
	app, err := laravel.New(laravel.Options{
		Config:   laraveltest.Config(),
		Env:      config.NewEnv(map[string]string{"CAPTCHA_SINGLE_PROCESS": "true"}),
		Packages: []laravel.Package{pkg},
		Views:    fstest.MapFS{"form.html": {Data: []byte(form)}},
		Routes:   routes,
	})
	if err != nil {
		panic(err)
	}
	return app
}

func captchaExampleRequest(app *laravel.App, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	if strings.HasPrefix(body, "{") {
		request.Header.Set("Content-Type", "application/json")
	} else if body != "" {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	response := httptest.NewRecorder()
	app.ServeHTTP(response, request)
	return response
}
