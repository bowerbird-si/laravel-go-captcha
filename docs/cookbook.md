# Cookbook

Tested Go recipes for contact forms, switching bot-protection drivers, keyed APIs, refresh flows, PHP config import, `Verdict` checks and `captchatest`.

Each recipe runs under `go test ./...` in `cookbook_test.go`, `session_rule_test.go` or `example_test.go`.

## Web contact form with a custom profile

Configure a `"contact"` profile starting from `captcha.Defaults()` (never the zero-value `Profile{}`), mount the package and validate with `captcha.Session().Profile("contact")`:

```go
pkg := captcha.New(func(cfg *captcha.Config) {
	cfg.SingleProcess = true // only for the default memory store
	contact := captcha.Defaults()
	contact.Length = 5
	contact.Width = 240
	contact.Height = 60
	contact.Attempts = 2
	cfg.Profiles["contact"] = contact
})

type ContactForm struct {
	Message string `json:"message"`
	Captcha string `json:"captcha"`
}

func (f *ContactForm) Rules() validation.Rules {
	return validation.For(
		f,
		rule.Field(&f.Captcha, rule.Required, captcha.Session().Profile("contact")),
	)
}
```

Render `<img src="{{captchaSrc "contact"}}" alt="Security code">` in the form template.

`SingleProcess` lets the `memory` cache store boot, even outside production. Drop it when the app uses Redis or a database cache; see [Troubleshooting](troubleshooting.md#boot-fails-with-a-memory-store-error-in-development-or-tests).

## Switch bot-protection drivers without changing your form

Keep the form the same when deployment configuration selects a different challenge. This example
switches between session and keyed captcha and adds no provider dependencies.

1. **One answer field.** Every widget submits its answer or token as `challenge`, and the form
   displays validation errors under that name. Set `cfg.Field = "challenge"` on `captcha.New(...)`
   (or add `"challenge"` to `web.Errors.DontFlash` if other forms still use `captcha`, or when
   another driver runs without the captcha package) so `challenge` is never flashed into the
   session on an HTML redirect, even if a binding error rejects the request before the captcha rule
   runs. A driver can submit extra fields such as `captcha_key`.
2. **One fail-closed rule.** Select an implicit `validation.Rule` from trusted application config,
   never from submitted data. Reject an unknown driver at startup. Opt into
   `FailClosedWhenDisabled()` so a disabled captcha cannot let submissions through.
3. **One template interface.** Have the form call application-owned `challengeWidget` and
   `challengeScripts` partials. Use the same configured driver to select what they render, and
   never prefill the answer from old input.

Use the following with the captcha package installed and your form's GET and POST routes in the
`web` middleware group, so either driver can be selected. Import `fmt`, `go.laravel.com/validation`,
`go.laravel.com/validation/rule` and the captcha package.

```go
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
```

Resolve `selected, err := challengeRule(driver)` before registering the routes and return any
configuration error. In the POST handler initialize `f := botProtectedForm{challenge: selected}`
and call `r.ValidateInto(&f)`. Forward a validation error with `web.Fail(err)`. A rejected challenge
appears under `challenge` after an HTML redirect or in the JSON 422 response.

Pass the configured driver as `.Driver` to the form view. For the keyed driver, issue the challenge
in the GET handler as in the [server-rendered keyed form](#server-rendered-keyed-form-with-nostore-and-refresh-script)
below, pass it as `.Captcha`, and mark the page `no-store`. The session driver just points to the
built-in image route.

```html
{{define "challengeWidget"}}
    {{if eq .Driver "captcha"}}
        <img src="{{captchaSrc "default"}}" alt="Security code">
    {{else if eq .Driver "keyed"}}
        <div data-captcha-field>
            {{captchaField .Captcha}}
            <button type="button" data-captcha-refresh>New image</button>
        </div>
    {{end}}
    <input name="challenge" autocomplete="off" required>
{{end}}
{{define "challengeScripts"}}
    {{if eq .Driver "keyed"}}
        <script src="{{vendorAsset "captcha" "refresh.js"}}"></script>
    {{end}}
{{end}}

<form method="post">
    {{csrfField}}
    <textarea name="message"></textarea>
    {{template "challengeWidget" .}}
    <button>Send</button>
</form>
{{template "challengeScripts" .}}
```

To pair this pattern with Cloudflare Turnstile as the hosted driver, follow the companion
[shared challenge recipe in `laravel-go-turnstile`](https://oss.bowerbird.si/go-turnstile/docs/cookbook/#shared-challenge):
return `laravelturnstile.Rule()` for the `"turnstile"` case, render
`{{turnstileWidget "data-response-field-name" "challenge"}}` and `{{turnstileScripts}}` in the
shared partials, and add `"challenge"` to `laravelturnstile.Config.DontFlashFields`. In tests,
exercise the CAPTCHA branch with `captchatest.Record(pkg)` rather than `captchatest.Disable()`,
because `FailClosedWhenDisabled()` rejects disabled captchas.

## Sessionless keyed API for SPAs and mobile apps

Expose a JSON POST route validated with `captcha.Keyed()`. Clients fetch `GET /captcha/api/default`, render `img`, and post `captcha` + `captcha_key`:

```go
type KeyedSubmission struct {
	Captcha    string `json:"captcha"`
	CaptchaKey string `json:"captcha_key"`
}

func (f *KeyedSubmission) Rules() validation.Rules {
	return validation.For(
		f,
		rule.Field(&f.Captcha, rule.Required, captcha.Keyed()),
	)
}
```

Use `captcha.Keyed().Profile("contact")` to bind a keyed API endpoint to a specific profile, or `captcha.KeyedWith(key)` when the challenge key comes from a header or route parameter.

## Server-rendered keyed form with `NoStore` and refresh script

Issue a keyed challenge in your GET handler, mark the response `no-store` with `ch.NoStore(...)`, and include the built-in refresh script so visitors can request a fresh image without reloading the page:

```go
router.Get("/contact", func(r *web.Request) *web.Response {
	ch, err := captcha.Issue(r, "default")
	if err != nil {
		return web.Fail(err)
	}
	return ch.NoStore(web.View("contact", struct{ Captcha captcha.Challenge }{ch}))
})
```

```html
<form method="post">
    {{csrfField}}
    <div data-captcha-field>
        {{captchaField .Captcha}}
        <button type="button" data-captcha-refresh>Refresh</button>
    </div>
    <input name="captcha" autocomplete="off" required>
    <button>Send</button>
</form>
<script src="{{vendorAsset "captcha" "refresh.js"}}"></script>
```

## Import a PHP `config('captcha')` export and enable math mode

Convert an exported PHP config JSON file with `captcha.ParsePHPConfig`, then copy the fields you need into the package config. Turn on arithmetic mode or `captcha.NoDeadline` explicitly in Go:

```go
imported, err := captcha.ParsePHPConfig([]byte(`{
	"characters": "2346789abcdefghjmnpqrtuxyz",
	"default": { "length": 6, "width": 200, "height": 50, "quality": 90, "expire": 120 }
}`))
if err != nil {
	return err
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
```

Don't replace the whole config with `*dst = imported`. `Register` reads `CAPTCHA_DISABLE`, `CAPTCHA_STORE`, `CAPTCHA_SINGLE_PROCESS`, `CAPTCHA_THROTTLE` and `CAPTCHA_FAILURES` before the callbacks run, and `ParsePHPConfig` starts from the package defaults, so a full copy discards those settings.

`ParsePHPConfig` validates the imported config before returning and rejects non-positive expiry values. When a profile has no time limit, set `profile.Expire = captcha.NoDeadline` in Go after import.

## Direct `CheckKeyed` handling `Verdict`, `ErrTooManyFailures` and `ErrContended`

Inspect `Verdict` and sentinel errors directly when building custom retry or rate-limit UX:

```go
verdict, err := captcha.From(ctx).CheckKeyed(ctx, key, answer, "contact")
switch {
case errors.Is(err, captcha.ErrTooManyFailures):
	return "rate_limited", nil
case errors.Is(err, captcha.ErrContended): // other checks kept changing the challenge
	return "retry_or_refresh", nil
case err != nil:
	return "", err
}

switch verdict.Kind {
case captcha.Passed:
	return "ok", nil
case captcha.Wrong:
	if verdict.Remaining == 0 {
		return "refresh_required", nil
	}
	return "try_again", nil
default:
	return "refresh_required", nil
}
```

Remember the argument order: `CheckKeyed(ctx, key, value, profile)` takes `value` **before** `profile`.

## Integration tests with `captchatest.Record`

Attach `captchatest.Record(pkg)` to the **exact same `*captcha.Captcha` instance** installed in `laravel.Options.Packages` so your tests observe real generated answers end to end:

```go
pkg := captcha.New(func(cfg *captcha.Config) {
	cfg.SingleProcess = true
})
rec := captchatest.Record(pkg)

app, err := laravel.New(laravel.Options{
	Config:   laraveltest.Config(),
	Packages: []laravel.Package{pkg},
	Routes:   routes,
})
// After GET /captcha/api/default returns challenge.Key:
answer := rec.AnswerFor(t, challenge.Key)
```

For session tests, call `rec.Answer(t, "default")` after requesting `GET /captcha/default` to read the recorded answer for that profile.

## Next steps

- Review all profile fields and environment variables in [Configuration](configuration.md).
- Diagnose store, quota and concurrency issues in [Troubleshooting](troubleshooting.md).
