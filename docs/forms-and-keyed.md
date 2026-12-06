# Forms and keyed challenges

Protect web forms with session captchas, wire keyed APIs and SPAs, add a refresh button and inspect verification verdicts in Go handlers.

Register `captcha.New(...)` in `laravel.Options.Packages` to install the routes, middleware, validation hooks and template functions automatically.

## Built-in routes and middleware

Installing `captcha.New(...)` mounts two fixed-prefix endpoints:

| Route | Name | Middleware | Response |
| --- | --- | --- | --- |
| `GET /captcha/{profile?}` | `captcha.image` | Web (session) | JPEG image (`image/jpeg`) with `Cache-Control: no-store` |
| `GET /captcha/api/{profile?}` | `captcha.api` | Bare (no session/CSRF) | JSON `{"sensitive":bool,"key":string,"img":"data:image/jpeg;base64,..."}` with `Cache-Control: no-store` |

An omitted URL profile selects `"default"`. The package also installs input middleware that captures raw invalid-input flags before transforms, redacts captcha fields from old input and attaches the trusted client IP to validation contexts—no manual normalizer exclusions are required.

## Session forms (server-rendered HTML)

Use the `captchaSrc` or `captchaImg` template helpers inside a form and attach `captcha.Session()`
in a parameterless `Rules() validation.Rules` method. Put the form and submission routes in the
`web` middleware group. The rule reads the live session from the validation context and returns
a configuration error if that context has no web request.

```html
<form method="post">
    {{csrfField}}
    <img src="{{captchaSrc "default"}}" alt="Security code">
    <input name="captcha" autocomplete="off" required>
    <button>Send</button>
</form>
```

```go
type ContactForm struct {
	Captcha string `json:"captcha"`
}

func (f *ContactForm) Rules() validation.Rules {
	return validation.For(
		f,
		rule.Field(&f.Captcha, rule.Required, captcha.Session()),
	)
}
```

Existing `Rules(r *web.Request) (validation.Rules, error)` methods can keep `captcha.Rule(r)`.
Both rules default to the `"default"` profile. Use `.Profile("contact")` to require another
profile and request that same profile in the image URL.

`captchaImg` accepts alternating HTML attribute name/value pairs, for example `{{captchaImg "flat" "class" "security-code" "alt" "Security code"}}`.

## Keyed challenges (APIs, SPAs and multi-tab forms)

Keyed challenges never touch the HTTP session, making them safe across multiple browser tabs, SPAs, mobile apps and JSON APIs:

1. Fetch a challenge from `GET /captcha/api/{profile?}` (or call `captcha.Issue(r, "default")` inside a GET handler).
2. Submit the answer together with the opaque key in `captcha_key` (or a custom field via `Config.KeyField`).
3. Validate with `captcha.Keyed()` (reads sibling `captcha_key`) or `captcha.KeyedWith(key)` (explicit key string):

```go
type APIForm struct {
	Captcha    string `json:"captcha"`
	CaptchaKey string `json:"captcha_key"`
}

func (f *APIForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Captcha, rule.Required, captcha.Keyed()))
}
```

All these rules pass by default when `CAPTCHA_DISABLE=true`, matching PHP's `disable` setting.
Add `.FailClosedWhenDisabled()` to a session or keyed rule to reject in that case, as in the
[shared bot-protection recipe](cookbook.md#switch-bot-protection-drivers-without-changing-your-form).

### Server-rendered keyed forms with refresh

When issuing a keyed challenge inside a web GET handler, call `ch.NoStore(...)` on the response so intermediate caches never store a single-use challenge, and render `{{captchaField .Captcha}}`:

```html
<form method="post">
    {{csrfField}}
    <div data-captcha-field>
        {{captchaField .Captcha}}
        <button type="button" data-captcha-refresh>New image</button>
    </div>
    <input name="captcha" autocomplete="off" required>
    <button>Send</button>
</form>
<script src="{{vendorAsset "captcha" "refresh.js"}}"></script>
```

Note that marshaling a `captcha.Challenge` struct directly to JSON does **not** emit `img`; call `ch.DataURI()` when building custom JSON payloads, or use the built-in `GET /captcha/api/{profile?}` endpoint.

## Direct checks and `Verdict` inspection

When you need boolean checks in a custom handler, call `captcha.Check(r, value, captcha.WithProfile("contact"))` or `captcha.CheckKey(ctx, key, value, "contact")`. Note the parameter order on keyed checks: **`value` comes before `profile`**.

To inspect why verification failed or how many attempts remain, call `captcha.From(ctx).CheckSession(r, value, ...)` or `captcha.From(ctx).CheckKeyed(ctx, key, value, profile)` to receive a `captcha.Verdict { Kind, Remaining }`:

- `captcha.Passed` — verified and atomically consumed.
- `captcha.Wrong` — answer did not match; `Remaining == 0` means the final attempt was just spent and the client must refresh; `Remaining == -1` means unlimited attempts.
- `captcha.Exhausted`, `captcha.Expired`, `captcha.Missing`, `captcha.ProfileMismatch` — challenge can no longer be satisfied; issue a fresh challenge.

## Next steps

- Configure production stores, `TrustStore` and rate limits in [Security and deployment](security-and-deployment.md).
- Copy tested examples from the [Cookbook](cookbook.md).
- Look up sentinel errors in [Troubleshooting](troubleshooting.md).
