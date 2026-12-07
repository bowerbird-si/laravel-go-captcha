# laravel-go-captcha

A self-hosted image captcha for Laravel for Go, ported from [mews/captcha](https://github.com/mewebstudio/captcha) 3.5.1 across 44 PHP-generated fixtures.

Challenges are rendered and verified on your own server using keyed HMAC-SHA256 verifiers and atomic CAS store commits, so nothing is sent to a third party.

## Start

| If you want to… | Read |
| --- | --- |
| Install the module and protect your first form | [Getting started](getting-started.md) |

## Guides

| If you want to… | Read |
| --- | --- |
| Configure profiles, fonts, backgrounds, limits and PHP config import | [Configuration](configuration.md) |
| Build session forms (`captcha.Session()`), keyed APIs, `FailClosedWhenDisabled()`, refresh buttons and `Verdict` checks | [Forms and keyed challenges](forms-and-keyed.md) |
| Test forms and record real challenge answers with `captchatest` | [Testing](testing.md) |

## Cookbook

| If you want to… | Read |
| --- | --- |
| Copy tested Go recipes for web forms, switching bot-protection drivers (including Turnstile), keyed APIs, refresh flows, PHP config import and `captchatest` | [Cookbook](cookbook.md) |

## Operations and security

| If you want to… | Read |
| --- | --- |
| Configure Redis/Postgres/SQLite stores, `TrustStore`, CAS concurrency and quotas | [Security and deployment](security-and-deployment.md) |
| Look up sentinel errors, `Verdict.Kind` outcomes and fixes for common pitfalls | [Troubleshooting](troubleshooting.md) |

## Migrating

| If you want to… | Read |
| --- | --- |
| Find the Go equivalent of every PHP `mews/captcha` call | [Migrating from PHP](migrating-from-php.md) |

Community package, not affiliated with Laravel.
