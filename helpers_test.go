package captcha_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	captcha "github.com/bowerbird-si/laravel-go-captcha"
	"github.com/bowerbird-si/laravel-go-captcha/captchatest"
)

func TestImgAttributeFilteringAndOrder(t *testing.T) {
	client, _ := newApp(t)
	img := captcha.Img(client.Context(), "contact",
		captcha.Attr{Name: "sRc", Value: "ignored"},
		captcha.Attr{Name: "aria-label", Value: `&"<>'`},
		captcha.Attr{Name: "space in name", Value: "ignored"},
		captcha.Attr{Name: "ONload", Value: "ignored"},
		captcha.Attr{Name: "méta", Value: "ignored"},
		captcha.Attr{Name: "x:href", Value: "ignored"},
		captcha.Attr{Name: "ALT", Value: ""},
		captcha.Attr{Name: "width", Value: "180"},
	)
	const want = `" aria-label="&amp;&quot;&lt;&gt;&#39;" ALT="" width="180">`
	_, attrs, _ := strings.Cut(string(img), "?")
	if len(attrs) < 8 || attrs[8:] != want {
		t.Errorf("Img = %s, want attributes %s", img, want)
	}
}

func TestCaptchaViewFunctions(t *testing.T) {
	keyField := `key"&'<>`
	pkg := newTestCaptcha(func(c *captcha.Config) { c.KeyField = keyField })
	client := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{pkg},
		Views: fstest.MapFS{"captcha.html": {Data: []byte(`
			<a href="{{captchaSrc "flat"}}">New code</a>
			{{captchaImg "" "class" "security-code" "srcset" "blocked" "style" "blocked" "attributionsrc" "blocked" "x-init" "blocked" "onclick" "blocked" "src" "blocked" "alt" "Code < 10"}}
			{{captchaField .Captcha}}
			<script src="{{vendorAsset "captcha" "refresh.js"}}"></script>
		`)}},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/form", func(r *web.Request) *web.Response {
				ch := captcha.Challenge{Profile: "mini", Key: `abc"&'<>`, Image: []byte("hello")}
				return ch.NoStore(web.View("captcha", struct{ Captcha captcha.Challenge }{ch}))
			})
		}},
	}, laraveltest.Env(map[string]string{"CACHE_STORE": "memory", "CAPTCHA_SINGLE_PROCESS": "true"}))

	page := client.Get("/form").AssertOK().AssertHeader("Cache-Control", "no-store")
	if strings.Contains(page.Body, "blocked") {
		t.Errorf("captchaImg retained a caller-supplied attribute outside the allowlist: %s", page.Body)
	}
	for _, want := range []string{
		`<a href="http://example.com/captcha/flat?`,
		`<img src="http://example.com/captcha/default?`,
		`class="security-code" alt="Code &lt; 10">`,
		`<img src="data:image/jpeg;base64,aGVsbG8=" data-captcha-url="/captcha/api/mini" alt="captcha">`,
		`<input type="hidden" name="key&quot;&amp;&#39;&lt;&gt;" value="abc&quot;&amp;&#39;&lt;&gt;">`,
	} {
		if !strings.Contains(page.Body, want) {
			t.Errorf("view is missing %q in %s", want, page.Body)
		}
	}
	_, rest, found := strings.Cut(page.Body, `src="http://example.com/vendor/captcha/refresh.js?id=`)
	hash, _, _ := strings.Cut(rest, `"`)
	if !found || len(hash) != 16 {
		t.Fatalf("view lacks the versioned refresh script: %s", page.Body)
	}
	client.Get("/vendor/captcha/refresh.js?id="+hash).AssertOK().
		AssertHeader("Cache-Control", "public, max-age=31536000, immutable").
		AssertSee("key.value = challenge.key")
}

func TestImageHelperIssuesSessionChallenge(t *testing.T) {
	pkg := newTestCaptcha()
	rec := captchatest.Record(pkg)
	client := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{pkg},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/image", func(r *web.Request) *web.Response { return captcha.Image(r, "") })
			route.Post("/check", func(r *web.Request) *web.Response {
				ok, err := captcha.Check(r, r.FormValue("answer"))
				if err != nil {
					return web.Fail(err)
				}
				return web.JSON(ok)
			})
		}},
	}, laraveltest.Env(map[string]string{"CACHE_STORE": "memory", "CAPTCHA_SINGLE_PROCESS": "true"}))

	client.Get("/image").AssertOK().
		AssertHeader("Content-Type", "image/jpeg").
		AssertHeader("Content-Disposition", `inline; filename="image.jpg"`).
		AssertHeader("Cache-Control", "no-store").
		AssertSessionPresent("captcha")
	client.Post("/check", map[string][]string{"answer": {rec.Answer(t, "")}}).AssertOK().AssertSee("true")
}

func TestIssuanceThrottle(t *testing.T) {
	entryPoints := []string{"/captcha/default", "/captcha/api/mini", "/issue", "/image"}
	for _, path := range entryPoints {
		t.Run(path, func(t *testing.T) {
			client := throttleApp(t, "").Freeze()
			for i := 1; i <= 30; i++ {
				res := client.Get(path)
				if res.Status != http.StatusOK {
					t.Fatalf("issuance %d returned %d: %s", i, res.Status, res.Body)
				}
			}
			client.Get(path).AssertTooManyRequests().AssertHeader("Retry-After", "60")
			client.WithIP("203.0.113.8").Get(path).AssertOK()
			client.Travel(59 * time.Second)
			client.Get(path).AssertTooManyRequests().AssertHeader("Retry-After", "1")
			client.Travel(time.Second)
			client.Get(path).AssertOK()
		})
	}
	t.Run("shared bucket", func(t *testing.T) {
		client := throttleApp(t, "4").Freeze()
		for _, path := range entryPoints {
			client.Get(path).AssertOK()
		}
		for _, path := range entryPoints {
			client.Get(path).AssertTooManyRequests()
		}
	})
}

func throttleApp(t *testing.T, limit string) *laraveltest.Client {
	t.Helper()
	// The package's named cache must enforce the limit even when the
	// application's default cache discards writes.
	cfg := laraveltest.Config()
	cfg.Cache.Store = "discard"
	env := map[string]string{
		"CAPTCHA_SINGLE_PROCESS": "true", "CAPTCHA_FAILURES": "0", "CAPTCHA_STORE": "memory",
	}
	if limit != "" {
		env["CAPTCHA_THROTTLE"] = limit
	}
	return laraveltest.New(t, laravel.Options{
		Config:   cfg,
		Env:      config.NewEnv(env),
		Packages: []laravel.Package{newTestCaptcha()},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/image", func(r *web.Request) *web.Response { return captcha.Image(r, "mini") })
			route.Get("/issue", func(r *web.Request) *web.Response {
				ch, err := captcha.Issue(r.Context(), "mini")
				if err != nil {
					return web.Fail(fmt.Errorf("issue: %w", err))
				}
				return ch.NoStore(web.Text(ch.Key))
			})
		}},
	}).WithIP("203.0.113.7")
}
