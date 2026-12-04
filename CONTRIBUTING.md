# Contributing to laravel-go-captcha

Thank you for helping. The general guide is the organisation's
[CONTRIBUTING.md](https://github.com/bowerbird-si/package-kit/blob/38eaecb09aa87f0e5e4f616ef1d477c17272f4a5/CONTRIBUTING.md), and the rules
are the [package standards](https://github.com/bowerbird-si/package-kit/blob/38eaecb09aa87f0e5e4f616ef1d477c17272f4a5/STANDARDS.md). This
page adds what is specific to this package.

Every kind of contribution is welcome: an issue, a reproduction, a failing test, a PHP case that behaves
differently, a docs fix or a feature. Pull requests written with AI assistants or by coding agents are
welcome too, on the same bar as any other: the tests and `scripts/kit ci` pass, and the description says
what you checked.

## Run the checks

```sh
scripts/kit ci          # everything CI runs
scripts/kit ci --list   # the steps; run one with scripts/kit ci <step>
```

You need git, Python 3.11 or newer and Go 1.27 or newer.

## Change behaviour

This package follows mews/captcha, and PHP is the oracle. Its fixtures are shared with another
port of the same package, which owns and regenerates them (`[fixtures] source` in `parity.toml`). Propose
new cases there; take new fixtures here with `scripts/kit parity sync`.

## Commits and pull requests

Conventional Commits (`fix: …`, `feat(config): …`, `feat!: …` for a breaking change). Describe what you
changed and how you tested it. A breaking change also adds a **Breaking:** line to `CHANGELOG.md`.
