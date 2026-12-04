# Migrating from PHP

Each mews/captcha call and its Go equivalent.

| PHP | Go |
| --- | --- |
| `'captcha' => 'required\|captcha'` | `rule.Field(&f.Captcha, rule.Required, captcha.Rule(r))` |
| `'captcha' => 'required\|captcha_api:'.$key.',math'` | `rule.Field(&f.Captcha, rule.Required, captcha.Keyed().Profile("math"))` |
| `captcha_src('flat')` | `captcha.Src(ctx, "flat")`, or `{{captchaSrc "flat"}}` in a template |
| `captcha_img('flat', ['class' => 'x'])` | `captcha.Img(ctx, "flat", captcha.Attr{Name: "class", Value: "x"})`, or `{{captchaImg "flat" "class" "x"}}` |
| `captcha('flat')` | `captcha.Image(r, "flat")` |
| `captcha_check($value)` | `captcha.Check(r, value)` |
| `captcha_api_check($value, $key, 'math')` | `captcha.CheckKey(ctx, key, value, "math")` |
| `Captcha::create('default', true)` | `captcha.Issue(ctx, "default")`: `Key`, `Sensitive`, `DataURI()` |
| `config/captcha.php` | `captcha.New(func(cfg *captcha.Config) { … })`, or `captcha.ParsePHPConfig` |
| `CAPTCHA_DISABLE` | `CAPTCHA_DISABLE` |

## What behaves differently

These differences are deliberate. Each one is tested against the PHP behaviour.

- **The API key is an opaque id.** PHP's key was a bcrypt hash of the answer, so a client could check guesses
  offline. Nothing the client receives here can check a guess.
- **A challenge answers only its own profile.** A rule without a profile means `default`, so name the
  profile in the rule when the form shows another one. In PHP, an image from any profile passed any rule.
- **Missing answers fail.** PHP's rule passed a missing or empty captcha when `required` was left out.
- **`"0"` is a valid answer.** PHP's rule failed it.
- **Surrounding spaces are ignored.** Answers are trimmed before the comparison.
- **The session holds only a marker.** The challenge lives in the store, so an old cookie or a newer image in
  another tab can't revive an earlier challenge. Requesting a keyed challenge never replaces a session one.
- **An unknown profile is a 404.** PHP served the class defaults for any name.
- **Settings never leak between profiles.** In PHP, a profile could inherit keys that the previous profile
  set.
- **Invalid settings stop the application at startup**, instead of failing on each request.
- **`HEAD` issues nothing**, and images are sent with `Cache-Control: no-store`.
- **The JPEG `quality` setting is used.** PHP always encoded at 75.
- **`captcha_img` escapes attribute values** and drops event-handler attributes. PHP didn't, and
  its output was escaped twice in Blade.
- **The default message is "The captcha is incorrect."** PHP showed the raw key `validation.captcha`.
- **Wrong answers are limited** per client and profile, and issuing images is limited per client.

To move a config file, export it with `json_encode(config('captcha'))` and read it with
`captcha.ParsePHPConfig`.
