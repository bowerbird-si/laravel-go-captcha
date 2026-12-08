# laravel-go-captcha

Self-hosted image captcha for Laravel for Go, based on mews/captcha: profiles, session and keyed modes,
one-time challenges and validation rules. Community package, not affiliated with Laravel.

This package follows the bowerbird-si [package standards](https://github.com/bowerbird-si/package-kit/blob/4957c6f251380a5e6335617773fd0c2a6bf5096e/STANDARDS.md)
at the kit commit pinned in `kit.toml`. The skills in `.agents/skills/` teach the workflows; read the
matching one before you start:

| Task | Skill |
| --- | --- |
| Port an ability, build order, tandem ports | `port-package` |
| Conformance cases, fixtures, `parity.toml` | `php-parity` |
| A new release of mews/captcha | `track-upstream` |
| `docs/` | `package-docs` |
| The README, badges, claims | `readme` |
| Version bumps, changelog, deprecations | `versioning` |
| Releases | `release-package` |
| Review before a release | `review-port` |
| Kit upgrades | `adopt-kit` |
| Outside issues and pull requests | `triage-contributions` |
| Framework gaps | `upstream-contribution` |

## Rules

- `scripts/kit ci` passes before every pull request.
- Every exported name has a doc comment naming its PHP equivalent. Examples are `Example*` functions.
- **Cover every PHP ability.** Each row in `parity.toml` is covered by named tests, diverged with a reason,
  or planned. Don't drop one silently.
- **PHP is the oracle.** The fixtures belong to laravel-rust-captcha, the port named in `parity.toml`
  `[fixtures] source`: copy them with `scripts/kit parity sync`, never edit them, and keep the owner's
  ability ids. Report a missing or wrong fixture to that repository.
- **One design with the Rust port.** The verifier, verdicts, limits and intended differences are shared
  with laravel-rust-captcha. A change to any of them is agreed with that port first.
- **Security.** Never store or send the answer. Checks fail closed. Consumption is atomic: exactly one
  correct submission wins and every comparison counts. Challenge-store writes never join the caller's
  database transaction. Every check reserves a unit of the failure limit before it reads anything.
- Implement from behaviour. mews/captcha is MIT-licensed and may be ported with the notice in `NOTICE`;
  never port from php-src, and never copy GD, which isn't MIT.
- Vendored skills in `.agents/skills/` are never edited here; `kit upgrade` replaces them.
- No telemetry, no network calls the package's purpose doesn't need.
- Commits and pull requests carry no AI attribution: no `Co-Authored-By:` trailer naming an AI tool and no
  "Generated with …" line. `.claude/settings.json` turns Claude Code's off; `oss-check` fails a commit that has one.
- Merge by fast-forward after a rebase. A merge never authorizes a release; a version tag needs the
  owner's approval.

## Layout

| Path | What |
| --- | --- |
| `*.go` | The package `captcha`: service, routes, rules, view helpers |
| `draw/` | The drawing pipeline, free of the framework |
| `assets/` | The bundled fonts and backgrounds; left out with the build tag `captcha_noassets` |
| `internal/challenge/` | Challenge records, the shared verifier and the compare-and-swap check |
| `captchatest/` | Helpers for applications' tests |
| `docs/` | User documentation, published on oss.bowerbird.si |
| `design/` | Specs, decisions, threat model |
| `testdata/conformance/` | The shared PHP fixtures, copied from their owner |
| `parity.toml` | The coverage matrix |
| `kit.toml` | The kit pin and settings |
