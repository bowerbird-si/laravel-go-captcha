# Troubleshooting

Look up sentinel errors, `Verdict.Kind` values and fixes for common store, recorder, concurrency, SQLite and profile configuration issues.

Match sentinel errors with `errors.Is`.

## Sentinel error reference

| Error | When it is returned | Fix |
| --- | --- | --- |
| `captcha.ErrUnknownProfile` | Request or call names a profile not in `Config.Profiles` | Register the profile on `cfg.Profiles` or use a shipped profile (`default`, `flat`, `mini`, `inverse`, `math`) |
| `captcha.ErrRendererBusy` | All `RenderConcurrency` slots stayed busy for 50 ms (HTTP endpoints return `503` with `Retry-After: 1`) | Increase `Config.RenderConcurrency`, shrink image dimensions or reduce blur |
| `captcha.ErrTooManyFailures` | Client IP exceeded `CAPTCHA_FAILURES` failed checks in the current clock minute | Surface a retry-later error or raise `CAPTCHA_FAILURES` (`0` disables) |
| `captcha.ErrContended` | Other checks kept changing the challenge through every commit retry (rare; a single race normally ends in an ordinary verdict) | Prompt the user to refresh or retry once |
| `*rate.TooManyAttemptsError` | Client IP exceeded `CAPTCHA_THROTTLE` image issuances in the rolling 60-second window | Back off on refreshes or adjust `CAPTCHA_THROTTLE` (`0` disables) |

## `Verdict.Kind` reference

| `Kind` | Meaning | Next action |
| --- | --- | --- |
| `captcha.Passed` | Verified and atomically consumed | Proceed |
| `captcha.Wrong` | Incorrect answer (`Remaining == 0` means final attempt spent; `-1` means unlimited) | Refresh if `Remaining == 0`, otherwise retry |
| `captcha.Exhausted` | Challenge already had zero remaining attempts | Issue a new challenge |
| `captcha.Expired` | Challenge passed its `Expire` deadline | Issue a new challenge |
| `captcha.Missing` | Challenge not found, evicted, already spent, or captchas disabled | Issue a new challenge |
| `captcha.ProfileMismatch` | Keyed challenge belongs to a different profile | Check with the same profile that issued the key |

## Common symptoms and fixes

### `captchatest.Record` never records any answers

- **Cause:** `captchatest.Record(pkg)` was called on a different `*captcha.Captcha` instance than the one passed in `laravel.Options.Packages`.
- **Fix:** Create `pkg := captcha.New(...)` once, pass that exact `pkg` to both `captchatest.Record(pkg)` and `Packages: []laravel.Package{pkg}`.

### Boot fails with a `memory` store error in development or tests

- **Cause:** `laravel-go-captcha` requires `SingleProcess: true` (or `CAPTCHA_SINGLE_PROCESS=true`) for the `memory` store **even outside production**.
- **Fix:** Set `cfg.SingleProcess = true` in single-process local/test setups, or configure Redis / PostgreSQL for multi-process deployments.

### `CAPTCHA_TRUST_STORE=true` has no effect in Go

- **Cause:** `laravel-go-captcha` reads only `CAPTCHA_DISABLE`, `CAPTCHA_STORE`, `CAPTCHA_SINGLE_PROCESS`, `CAPTCHA_THROTTLE` and `CAPTCHA_FAILURES` from the environment. `TrustStore` is a Go `Config` field, not an environment variable.
- **Fix:** Set `cfg.TrustStore = true` inside your `captcha.New(func(cfg *captcha.Config) { ... })` callback after confirming your custom or SQLite store provides atomic CAS.

### SQLite database locks or fails during captcha validation

- **Cause:** Captcha store writes run outside the caller's database transaction and require a separate SQLite file in production so rollbacks cannot restore spent challenges.
- **Fix:** Validate captchas **before** opening a SQLite write transaction, and point `Config.Store` at a separate SQLite database file (or Redis/PostgreSQL).

### `"math"` profile draws characters instead of arithmetic, or zero `Profile{}` fails validation

- **Cause:** Starting from a zero-value `captcha.Profile{}` leaves width, height, length and quality at `0`. Meanwhile, the shipped `"math"` profile follows PHP `mews/captcha` defaults (`Math: false`, length 9).
- **Fix:** Always initialize custom profiles with `p := captcha.Defaults()`, and set `p.Math = true` explicitly when you want arithmetic challenges (with `Attempts` between 1 and 3).

### Custom JSON handler marshaling `captcha.Challenge` is missing `img`

- **Cause:** `captcha.Challenge` does not marshal an `img` JSON field; the built-in `/captcha/api/{profile?}` handler builds `{sensitive, key, img}` explicitly.
- **Fix:** Use the built-in `/captcha/api/{profile?}` endpoint or include `ch.DataURI()` explicitly in your response DTO.

### Direct `CheckKey` fails with `ProfileMismatch` or wrong argument order

- **Cause:** In Go, `captcha.CheckKey(ctx, key, value, profile)` and `CheckKeyed(ctx, key, value, profile)` put **`value` before `profile`**.
- **Fix:** Pass `(ctx, key, userAnswer, profileName)` in that order, and pass a request context (`r` or `r.Context()`) whenever per-IP rate limits matter.

### Retrying after one typo fails even with the right answer

- **Cause:** Default profiles allow **one** attempt (`Attempts: 1`). The first wrong answer spends the challenge.
- **Fix:** Refresh the captcha after a failed attempt, or raise `profile.Attempts` intentionally.

### `captcha.Session()` fails with a `web` middleware group error

- **Symptom:** Validation returns `captcha: captcha.Session needs the web middleware group (StartSession), or pass the request with captcha.Rule(r)`.
- **Cause:** The route running `captcha.Session()` is not inside the `web` middleware group, so the validation context carries no session-enabled `*web.Request`.
- **Fix:** Mount the form's GET and POST routes in the `web` group, pass the request explicitly with `captcha.Rule(r)`, or switch to `captcha.Keyed()` for stateless JSON APIs.

### `CAPTCHA_DISABLE=true` or `captchatest.Disable()` rejects submissions

- **Cause:** The rule chains `.FailClosedWhenDisabled()`, which logs `captcha: rejecting submission because session captcha is disabled` (or `keyed captcha is disabled`) and returns the ordinary validation failure instead of bypassing validation.
- **Fix:** Keep captcha enabled when the CAPTCHA driver is active, and use `captchatest.Record(pkg)` in tests instead of `captchatest.Disable()`. If you want `CAPTCHA_DISABLE=true` to pass in a single-provider app, omit `.FailClosedWhenDisabled()`. See the [shared bot-protection recipe](cookbook.md#switch-bot-protection-drivers-without-changing-your-form).

### A custom `challenge` field is flashed back into old input

- **Cause:** By default `laravel-go-captcha` prevents `captcha` and `captcha_key` from flashing into the session on redirect, but a renamed or shared field such as `challenge` can be flashed if binding fails before the captcha rule runs or when another driver runs without the captcha package.
- **Fix:** Set `cfg.Field = "challenge"` in `captcha.New(...)`, or add `"challenge"` to `web.Errors.DontFlash` when other forms still use `captcha` or another provider handles the route.

### Visitors see someone else's challenge or `Missing` immediately on first submit

- **Cause:** A CDN or reverse proxy cached `GET /captcha/*` or a server-rendered page embedding a keyed challenge, serving the same single-use challenge ID to multiple visitors.
- **Fix:** Exclude `/captcha/*` from CDN caching (built-in endpoints already emit `Cache-Control: no-store`) and wrap every handler response that embeds a keyed challenge in `ch.NoStore(resp)`.

### Answer with leading spaces over 256 bytes fails even though the code is correct

- **Cause:** HTTP rules enforce a 256-byte limit on raw answers **before** whitespace trimming, and exceeding 256 bytes counts as a wrong attempt on the live challenge.
- **Fix:** Keep captcha input fields bounded (for example `maxlength="32"` in HTML) and do not pad submitted answers before sending them.

## Next steps

- Review production store and concurrency details in [Security and deployment](security-and-deployment.md).
- Copy tested examples from the [Cookbook](cookbook.md).
