# Cookbook

Tested Go recipes for contact forms, keyed JSON APIs, server-rendered keyed forms, PHP config import, direct `Verdict` checks and `captchatest.Record` tests.

Each recipe runs under `go test ./...` in `cookbook_test.go` and `example_test.go`.

## Web contact form with a custom profile

Configure a `"contact"` profile starting from `captcha.Defaults()` (never the zero-value `Profile{}`), mount the package and validate with `captcha.Rule(r).Profile("contact")`:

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

func (f *ContactForm) Rules(r *web.Request) (validation.Rules, error) {
	return validation.For(
		f,
		rule.Field(&f.Captcha, rule.Required, captcha.Rule(r).Profile("contact")),
	), nil
}
```

Render `<img src="{{captchaSrc "contact"}}" alt="Security code">` in the form template.

`SingleProcess` lets the `memory` cache store boot, even outside production. Drop it when the app uses Redis or a database cache; see [Troubleshooting](troubleshooting.md#boot-fails-with-a-memory-store-error-in-development-or-tests).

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
