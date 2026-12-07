# Forms and keyed challenges

Protect web forms with session captchas, wire keyed APIs and SPAs, add a refresh button, customize messages and inspect verification verdicts in Go handlers.

Register `captcha.New(...)` in `laravel.Options.Packages` to install the routes, middleware, validation hooks and template functions automatically.

## Built-in routes and middleware

Installing `captcha.New(...)` mounts two fixed-prefix endpoints:

| Route | Name | Middleware | Response |
| --- | --- | --- | --- |
| `GET /captcha/{profile?}` | `captcha.image` | Web (session) | JPEG image (`image/jpeg`) with `Cache-Control: no-store` |
| `GET /captcha/api/{profile?}` | `captcha.api` | Bare (no session/CSRF) | JSON `{"sensitive":bool,"key":string,"img":"data:image/jpeg;base64,..."}` with `Cache-Control: no-store` |

An omitted URL profile selects `"default"`. The package also installs input middleware that captures raw invalid-input flags before transforms, redacts captcha fields from old input and attaches the trusted client IP to validation contexts—no manual normalizer exclusions are required.

## Session forms (server-rendered HTML)

Use the `captchaSrc` or `captchaImg` template helpers inside a form and attach `captcha.Session()` in a parameterless `Rules() validation.Rules` method. Put the form and submission routes in the `web` middleware group. The rule reads the live session from the validation context and returns a configuration error if that context has no web request.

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

Existing `Rules(r *web.Request) (validation.Rules, error)` methods can keep `captcha.Rule(r)`. Both rules default to the `"default"` profile. Use `.Profile("contact")` to require another profile and request that same profile in the image URL.

`captchaImg` accepts alternating HTML attribute name/value pairs, for example `{{captchaImg "flat" "class" "security-code" "alt" "Security code"}}`.

## Keyed challenges (APIs, SPAs and multi-tab forms)

Keyed challenges never touch the HTTP session, making them safe across multiple browser tabs, SPAs, mobile apps and JSON APIs.

1. Request a challenge from `GET /captcha/api/{profile?}`:

```json
{ "sensitive": false, "key": "q2Zt0f...", "img": "data:image/jpeg;base64,..." }
```

2. Submit the answer alongside the opaque key in `captcha_key` (or a custom field set via `Config.KeyField`):

```json
{ "captcha": "x7k2p", "captcha_key": "q2Zt0f..." }
```

3. Validate with `captcha.Keyed()` (reads sibling `captcha_key`) or `captcha.KeyedWith(key)` (explicit key string):

```go
type APIForm struct {
	Captcha    string `json:"captcha"`
	CaptchaKey string `json:"captcha_key"`
}

func (f *APIForm) Rules() validation.Rules {
	return validation.For(
		f,
		rule.Field(&f.Captcha, rule.Required, captcha.Keyed().Profile("math")),
	)
}
```

### Server-rendered keyed forms with refresh

Call `captcha.Issue(r.Context(), "contact")` inside a web GET handler, wrap the response with `ch.NoStore(...)` so intermediate caches never store a single-use challenge, and render `{{captchaField .Captcha}}`:

```go
func showContact(r *web.Request) *web.Response {
	ch, err := captcha.Issue(r, "contact")
	if err != nil {
		return web.Fail(err)
	}
	return ch.NoStore(web.View("contact", struct{ Captcha captcha.Challenge }{ch}))
}
```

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

Marshaling a `captcha.Challenge` struct directly to JSON does **not** emit `img`; call `ch.DataURI()` when building a custom JSON DTO, or use the built-in `GET /captcha/api/{profile?}` endpoint. Challenges issued from handlers share the same per-client `CAPTCHA_THROTTLE` quota as the built-in routes.

## Custom messages and fail-closed mode

The default failure message is `captcha.DefaultMessage` (`"The :attribute is incorrect."`). Wrap any session or keyed rule with `rule.Message(...)` to customize the error, and chain `.FailClosedWhenDisabled()` when bot protection must reject submissions if `CAPTCHA_DISABLE=true` is set by mistake:

```go
contactRule := rule.Message(
	captcha.Session().Profile("contact").FailClosedWhenDisabled(),
	"The security code did not match. Please try again.",
)

keyedRule := rule.Message(
	captcha.KeyedWith(submittedKey).Profile("math").FailClosedWhenDisabled(),
	"Please solve the math code again.",
)
```

- All captcha rules are **implicit**: missing or blank answers fail even without `rule.Required`. Pairing with `rule.Required` lets you give missing answers a distinct message from wrong answers.
- Plain rules without `.FailClosedWhenDisabled()` pass when `CAPTCHA_DISABLE=true`, matching PHP's `disable` option. See the [shared bot-protection recipe](cookbook.md#switch-bot-protection-drivers-without-changing-your-form).

## Direct checks and `Verdict` inspection

When you need a boolean result in a custom handler, call `captcha.Check(r, value, captcha.WithProfile("contact"))` or `captcha.CheckKey(r.Context(), key, value, "contact")`. Note the parameter order on keyed checks: **`value` comes before `profile`**.

To inspect why verification failed or how many attempts remain, call `captcha.From(ctx).CheckSession(r, value, ...)` or `captcha.From(ctx).CheckKeyed(ctx, key, value, profile)` to inspect `captcha.Verdict { Kind, Remaining }`:

```go
verdict, err := captcha.From(r.Context()).CheckKeyed(r.Context(), key, answer, "contact")
if err != nil {
	return err
}

switch verdict.Kind {
case captcha.Passed:
	// Verified and atomically consumed.
case captcha.Wrong:
	if verdict.Remaining == 0 {
		// Final attempt spent; issue a fresh challenge.
	}
case captcha.Exhausted, captcha.Expired, captcha.Missing, captcha.ProfileMismatch:
	// Challenge can no longer be satisfied; issue a fresh challenge.
}
```

- `captcha.Passed` — verified and atomically consumed.
- `captcha.Wrong` — answer did not match; `Remaining == 0` means the final attempt was just spent and the client must refresh; `Remaining == -1` means unlimited attempts.
- `captcha.Exhausted`, `captcha.Expired`, `captcha.Missing`, `captcha.ProfileMismatch` — challenge can no longer be satisfied; issue a fresh challenge.

## Next steps

- Configure production stores, `TrustStore`, key rotation and rate limits in [Security and deployment](security-and-deployment.md).
- Copy tested examples from the [Cookbook](cookbook.md).
- Look up sentinel errors in [Troubleshooting](troubleshooting.md).
