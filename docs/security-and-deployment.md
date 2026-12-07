# Security and deployment

Configure production stores, atomic CAS guarantees, SQLite separation, rate limits, key rotation and asset packaging for `laravel-go-captcha`.

## Security design

### What is stored

Each image is a challenge with a 128-bit random unpadded base64url ID. The store keeps a `Record` with the ID, mode (`session` or `keyed`), profile name, attempt limit, used count, deadline, state (`open`, `consumed` or `exhausted`) and an HMAC-SHA256 verifier bound to the ID, profile and normalized answer. Plaintext answers are never stored, logged or transmitted.

The package's input middleware automatically excludes the configured answer and key fields (`Config.Field` and `Config.KeyField`, defaulting to `captcha` and `captcha_key`) from flashed old input. If another driver or form uses a custom field name, set `cfg.Field` or add it to `web.Errors.DontFlash`.

### One pass per challenge

Every verification commits through atomic compare-and-swap (CAS) so concurrent correct submissions never pass more than once:

1. Issuing writes the open challenge record (using add-if-absent for keyed challenges, or replacing the previous session challenge for the same hashed session ID and profile).
2. A check reserves one failure-quota unit up front, then reads the live record and commits the new state (`consumed`, `exhausted`, or incremented `used`) via CAS.
3. If two requests race on the same challenge, the losing check re-reads the updated record and retries cleanly, normally returning an ordinary verdict (`Missing` or `Exhausted`). It returns `captcha.ErrContended` only if concurrent mutations persist through every retry.
4. Spent records remain in the store until retention expires so replay attempts cannot recreate or re-consume a challenge.

All store operations run on an outside-transaction writer context with a 2-second timeout. A store failure or timeout fails closed and never passes a challenge.

### Session isolation, answer limits and OCR limits

- **Session marker isolation:** the HTTP session stores only a generation marker for the last issued image, while the challenge record lives in the cache store keyed by a SHA-256 hash of the session ID and profile. An old session cookie cannot revive a previously spent or replaced image, and issuing a keyed challenge never overwrites a session challenge.
- **256-byte raw answer cap:** HTTP rules enforce a 256-byte limit on the raw submitted answer **before** whitespace trimming. Answers over 256 bytes and non-string answers fail validation and consume an attempt on the live challenge.
- **Math profile entropy:** arithmetic challenges have a small answer space, so `Config` validation caps `Attempts` at 1–3 when `Math` is enabled.
- **What a captcha cannot do:** an image captcha slows automated submissions but does not defeat a determined attacker with OCR. Pair it with route rate limits and provide an accessible alternative for visitors who cannot read the image.

## Store requirements and `TrustStore`

Every process serving your application must share the same challenge store so a check always sees the process that issued the image:

| Store backend | Production requirements |
| --- | --- |
| Built-in Redis cache | Supported out of the box; no `TrustStore` flag required. Set `max_retries=-1` if you want exact quota give-back on retries |
| Non-SQLite database cache (PostgreSQL, MySQL) | Supported out of the box; no `TrustStore` flag required |
| SQLite database cache | In production, always requires `cfg.TrustStore = true` and a file-backed database that is **not** the application's database file. Run checks **outside** application write transactions so rollbacks cannot undo consumed challenges |
| Custom store implementation | Must implement atomic CAS and counters; confirm explicitly with `cfg.TrustStore = true` in Go (`TrustStore` is a Go config field, **not** an environment variable) |
| `memory` store | Requires `CAPTCHA_SINGLE_PROCESS=true` (or `cfg.SingleProcess = true`) **even outside production** |
| `discard` / `failover` stores | Always rejected |

Configure a dedicated production store and tune concurrency and quotas in `captcha.New(...)`:

```go
pkg := captcha.New(func(cfg *captcha.Config) {
	cfg.Store = "redis"
	cfg.Throttle = 30
	cfg.Failures = 10
	cfg.RenderConcurrency = 4
	cfg.NoDeadlineLifetime = 24 * time.Hour
})
```

For a single-node production deployment backed by a **separate** SQLite file or a custom CAS-capable store, set `cfg.TrustStore = true` explicitly in Go:

```go
pkg := captcha.New(func(cfg *captcha.Config) {
	cfg.Store = "captcha_sqlite"
	cfg.TrustStore = true
})
```

## Rate limits and render concurrency

Two per-client-IP quotas protect your renderer and store from abuse (environment variables are read first, then `captcha.New` callbacks override):

| Setting | Env var | Default | Window & behaviour |
| --- | --- | --- | --- |
| Image issuance quota | `CAPTCHA_THROTTLE` | `30` | **Rolling** 60-second window per client IP across routes and `Issue`; overflow returns Laravel's `*rate.TooManyAttemptsError` (`0` disables) |
| Failed check quota | `CAPTCHA_FAILURES` | `10` | Fixed clock minute per client IP and profile; overflow returns `captcha.ErrTooManyFailures` (`0` disables) |
| Render concurrency | `Config.RenderConcurrency` | `0` (`GOMAXPROCS`) | Limits parallel JPEG draws; requests wait up to 50 ms before returning `503` (`Retry-After: 1`) / `captcha.ErrRendererBusy` |
| No-deadline retention | `Config.NoDeadlineLifetime` | `24h` | Retention window for profiles with `Expire = captcha.NoDeadline` |

Keep clocks synchronized across application nodes sharing a store and avoid evicting live counter keys early—if a counter key is evicted mid-window, subsequent requests start a fresh count. When no client IP is attached to the context (for example a direct `CheckKey` call without a request context), callers share one fallback quota bucket; pass the request context (`r` or `r.Context()`) whenever per-IP quotas matter.

## Key rotation, caching and minimal builds

- **Key rotation:** verifiers check against the current `APP_KEY` and any configured previous application keys, so rotating `APP_KEY` does not invalidate open challenges.
- **CDN and proxy caching:** both built-in endpoints send `Cache-Control: no-store`. Never cache `/captcha/*` at a CDN or reverse proxy, and always wrap server-rendered pages that embed a keyed challenge with `ch.NoStore(resp)` so two visitors never receive the same single-use challenge.
- **Disabling captchas (`CAPTCHA_DISABLE=true` / `cfg.Disable = true`):** plain rules (`Session`, `Rule`, `Keyed`, `KeyedWith`) pass automatically as in PHP, while `Issue` returns an error, `Image` returns `404`, and direct `Check*` calls return `Missing` / `false`.
- **Mandatory bot protection:** add `.FailClosedWhenDisabled()` to the selected session or keyed rule when switching between bot-protection providers. When disabled, it returns the ordinary validation failure even without a session and logs a warning without logging the answer. For real verification in tests, use `captchatest.Record`.
- **Omitting bundled assets:** build with `-tags captcha_noassets` to strip bundled fonts and backgrounds (`assets.FS()` returns `nil`) when supplying your own `Config.AssetFS` or local files.

## Next steps

- Review all profile and environment settings in [Configuration](configuration.md).
- Copy complete tested configurations from the [Cookbook](cookbook.md).
- Diagnose store, quota and concurrency errors in [Troubleshooting](troubleshooting.md).
