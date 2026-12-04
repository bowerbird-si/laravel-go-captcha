# laravel-go-captcha

[![CI](https://github.com/bowerbird-si/laravel-go-captcha/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/bowerbird-si/laravel-go-captcha/actions/workflows/ci.yml)
[![Go 1.27](https://img.shields.io/badge/go-1.27-blue)](go.mod)
[![Licence: MIT](https://img.shields.io/badge/licence-MIT-blue)](LICENSE)

Self-hosted image captcha for Laravel for Go, based on [mews/captcha](https://github.com/mewebstudio/captcha).
Nothing is sent to a third party. Community package, not affiliated with Laravel.

**Status: work in progress, not released.** The module path is `github.com/bowerbird-si/laravel-go-captcha`.
There is no version tag yet.

## What it does

- Draws captcha images from named profiles, like mews/captcha's `config/captcha.php`.
- Session captchas for forms (`GET /captcha/{profile}`) and keyed captchas for APIs
  (`GET /captcha/api/{profile}`), with the validation rules `captcha.Rule(r)` and `captcha.Keyed()`.
- Stores each challenge in the application's cache. A check consumes it atomically: of many
  concurrent correct answers, exactly one passes.

## Differences from PHP

The port keeps the routes, profiles and rules, and changes these on purpose:

- The API key is an opaque challenge id. PHP's key was a bcrypt hash of the answer that a client could
  check guesses against offline.
- A challenge answers only the profile it was issued for. A rule without a profile means `default`.
- The rule fails a missing or blank answer even without `required`.
- The answer `"0"` is a valid answer.
- Surrounding spaces in an answer are ignored.
- An unknown profile is a 404, and a profile with invalid settings stops the application at startup.
- `HEAD` on an image route issues nothing.
- Images are sent with `Cache-Control: no-store`, and the JPEG `quality` setting is honoured.
- Each profile starts from the class defaults; settings never carry over from one profile to the next.

Each difference is tested: [`testdata/conformance/differences.json`](testdata/conformance/differences.json)
lists the PHP result and the port's result.

## Testing against PHP

The PHP behaviour is recorded by running the real mews/captcha 3.5.1 in a pinned PHP project, which lives in
[laravel-rust-captcha](https://github.com/bowerbird-si/laravel-rust-captcha/tree/main/conformance), the Rust
port. Both ports test against the same fixtures, copied unchanged into
[`testdata/conformance`](testdata/conformance). They also share the answer verifier, byte for byte, through
shared known-answer vectors.

```sh
go test -race ./...
```

The Postgres tests run when `CAPTCHA_TEST_POSTGRES_URL` points at a scratch database.

## Credits

Based on [mews/captcha](https://github.com/mewebstudio/captcha) by MeWebStudio (Muharrem ERİN), MIT. See
[NOTICE](NOTICE).

## Licence

MIT. Copyright (c) 2026 Bowerbird SI.
