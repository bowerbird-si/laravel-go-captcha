# laravel-go-captcha

Self-hosted image captcha for Laravel for Go, a port of the PHP package `mews/captcha` (MIT). Module
`github.com/bowerbird-si/laravel-go-captcha`, package `captcha`. It depends on `go.laravel.com`.

The plan is the Linear document "Captcha (Go): plan" (project "Package Garden"). The design is shared with the
Rust port `laravel-rust-captcha` ("Captcha: plan"): the same verifier, verdicts, limits and intended
differences.

## Rules

- **Cover every PHP ability.** Each one in the plan's coverage matrix has a Go counterpart and a test, or a
  written reason. Don't drop one silently.
- **PHP is the oracle.** `testdata/conformance/` is copied unchanged from laravel-rust-captcha's
  `conformance/fixtures` at the commit in `testdata/conformance/SOURCE`. Never edit it here. Report missing or
  wrong entries to the Rust port, then copy the folder again.
- **Security.** Never store or send the answer. Checks fail closed. Consumption is atomic: exactly one correct
  submission wins and every comparison counts. Challenge-store writes never join the caller's database
  transaction.
- **Implement from behaviour.** mews/captcha and Intervention Image are MIT; GD is not ours to copy.
- **Docs.** Every exported name has a doc comment with its PHP equivalent. Examples are `Example*` functions.
- `gofmt`, `go vet`, `go mod tidy -diff` and `go test -race ./...` must pass. Go 1.27.
- CI runs on GitHub-hosted runners (`ubuntu-24.04`), on push and pull request only. Actions stay pinned by
  full SHA with a version comment. No repository secrets, no scheduled workflows, no dependency bots.
- Public repository: commit as "Bowerbird SI" with the no-reply email; merge by fast-forward
  (`git push origin <branch>:main` after a rebase), never with GitHub's merge button.
- A version tag needs the owner's release approval. A merge never authorizes a release.
