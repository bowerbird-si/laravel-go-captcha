# Captcha threat model

The design is shared with laravel-rust-captcha. This file records the Go port's controls and the tests that
show them. The package is in development; a human maintainer reviews the release candidate.

## Trust boundaries

Browsers and API clients can replay identifiers, submit arbitrary answers and send many requests in
parallel. The application key, the settings and the challenge store are server-side assets. An image
necessarily shows the challenge to the client, so it is open to OCR and human solving services. Pair the
captcha with application throttling, and offer an accessible alternative.

## Controls

- **Offline guessing and disclosure.** Answers and challenge ids come from the OS random generator. The
  store keeps only an HMAC verifier bound to the challenge id and profile, compared in constant time.
  Answers never appear in responses, headers, cookies, the session or flashed input
  (`security_test.go::TestAnswersAndVerifiersStayOffTheWire`). Images are `Cache-Control: no-store`.
- **Replay and cross-profile use.** Each challenge is bound to its mode and profile. A check consumes it
  with a compare-and-swap: of many simultaneous correct answers exactly one passes, on SQLite, Postgres and
  Redis (`store_test.go`, `redis_test.go`). A wrong mode or profile doesn't consume it. Missing records,
  store faults, timeouts and cancellation fail closed.
- **Store integrity.** Store operations run outside the caller's transaction, read from the writer and wait
  at most 2 seconds. A rollback can't restore a used challenge, and a lagging replica can't serve an old one
  (`replica_test.go`). Stores that can't guarantee this are refused at startup.
- **Brute force.** Every check reserves one unit of the per-client, per-profile failure limit before it
  reads the record, and keeps it only for a wrong answer, so concurrent guesses can't exceed the limit.
- **Malformed input.** Answers over 256 bytes, invalid UTF-8 or containing U+FFFD are always wrong.
  `internal/challenge/fuzz_test.go::FuzzCheck` checks that no input passes without the answer.
- **Resource exhaustion and output injection.** Issuance, wrong answers, input size, retention, render
  concurrency and render wait are bounded. Asset sizes and profile ranges are checked at startup.
  `captcha.Img` escapes attribute values and drops unsafe attribute names.

## Release evidence

Before a release: the security suite and the shared verifier vectors pass on every supported store, the
fuzz targets have run, and a human maintainer has reviewed the release candidate.
