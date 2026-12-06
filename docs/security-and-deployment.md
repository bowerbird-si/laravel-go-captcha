# Security and deployment

Configure production cache stores, atomic compare-and-swap (CAS) guarantees, SQLite separation, rate-limit quotas and asset packaging for `laravel-go-captcha`.

Challenges never store or transmit plaintext answers: every challenge receives a 128-bit random unpadded base64url ID and a server-side HMAC-SHA256 verifier bound to the ID, profile name and normalized answer (verifiable under both the current and previous `APP_KEY`).

## Store requirements and `TrustStore`

`laravel-go-captcha` commits every check result with compare-and-swap (CAS) and retains spent state until retention expires so concurrent correct submissions never pass more than once. When two requests race on the same challenge, the losing check retries its commit and normally returns an ordinary verdict. It returns `captcha.ErrContended` only when other checks keep changing the challenge through every retry.

| Store backend | Production requirements |
| --- | --- |
| Built-in Redis cache | Supported out of the box; no `TrustStore` flag required. Set `max_retries=-1` if you want exact quota give-back on retries |
| Non-SQLite database cache (PostgreSQL, MySQL) | Supported out of the box; no `TrustStore` flag required |
| SQLite database cache | In production, always requires `cfg.TrustStore = true` and a file-backed database that is **not** the application's database file. Run checks **outside** application write transactions so rollbacks cannot undo consumed challenges |
| Custom store implementation | Must implement atomic CAS and counters; confirm explicitly with `cfg.TrustStore = true` in Go (`TrustStore` is a Go config field, **not** an environment variable) |
| `memory` store | Requires `CAPTCHA_SINGLE_PROCESS=true` (or `cfg.SingleProcess = true`) **even outside production** |
| `discard` / `failover` stores | Always rejected |

All store operations run on an outside-transaction writer context with a 2-second timeout.

## Rate limits and render concurrency

Two per-client-IP quotas protect your renderer and store from abuse (configured via environment variables or `captcha.New` callbacks; env is read first, then callbacks override):

| Setting | Env var | Default | Window & behaviour |
| --- | --- | --- | --- |
| Image issuance quota | `CAPTCHA_THROTTLE` | `30` | **Rolling** 60-second window per client IP; overflow returns Laravel's `*rate.TooManyAttemptsError` (`0` disables) |
| Failed check quota | `CAPTCHA_FAILURES` | `10` | Fixed clock minute per client IP and profile; overflow returns `captcha.ErrTooManyFailures` (`0` disables) |
| Render concurrency | `Config.RenderConcurrency` | `0` (`GOMAXPROCS`) | Limits parallel JPEG draws; requests wait up to 50 ms before returning `503` (`Retry-After: 1`) / `captcha.ErrRendererBusy` |
| No-deadline retention | `Config.NoDeadlineLifetime` | `24h` | Retention window for profiles with `Expire = captcha.NoDeadline` |

When no client IP is attached to the context (for example a direct `CheckKey` call without a request context), callers share a single fallback quota bucket—pass the request context (`r` or `r.Context()`) whenever per-IP limits matter.

## Disabling captchas and minimal builds

- **`CAPTCHA_DISABLE=true` / `cfg.Disable = true`:** plain rules (`Session`, `Rule`, `Keyed`, `KeyedWith`) pass automatically as in PHP. `Issue` returns a disabled error, `Image` returns `404`, and direct `Check*` calls return `Missing` / `false`.
- **Mandatory bot protection:** add `.FailClosedWhenDisabled()` to the selected session or keyed rule. When disabled, it returns the ordinary validation failure even without a session and logs a warning without logging the answer. Don't switch drivers based on submitted fields or retry failed verification with another driver. For real verification in tests, use `captchatest.Record`.
- **Omitting bundled assets:** build with `-tags captcha_noassets` to strip the bundled fonts and backgrounds (`assets.FS()` returns `nil`) when supplying your own `Config.AssetFS` or local files.
- **Caching responses:** never cache HTML or JSON pages that embed keyed challenges; wrap responses with `ch.NoStore(resp)`.

## Next steps

- Copy complete tested configurations from the [Cookbook](cookbook.md).
- Diagnose store, quota and concurrency errors in [Troubleshooting](troubleshooting.md).
