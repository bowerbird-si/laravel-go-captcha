# Testing

Use the `captchatest` package to bypass captchas or record issued answers in Laravel for Go tests without reading images.

## Turn the captcha off

Use `captchatest.Disable()` for tests that exercise unrelated form behavior and do not need to test the captcha itself:

```go
client := laraveltest.New(t, options, captchatest.Disable())
```

`captchatest.Disable()` sets `CAPTCHA_DISABLE=true` on that test application only: plain validation rules pass and the captcha HTTP routes are not registered. Note that direct `pkg.Check` / `pkg.CheckKeyed` calls are not bypassed by `CAPTCHA_DISABLE`, and rules built with `.FailClosedWhenDisabled()` still reject submissions when disabled—test [shared bot-protection forms](cookbook.md#switch-bot-protection-drivers-without-changing-your-form) with `captchatest.Record(pkg)` instead.

## Answer a session form challenge

To exercise the real captcha flow end to end, attach `captchatest.Record(pkg)` before booting the test application. Because a test app runs in one process, it can use the `memory` store with `CAPTCHA_SINGLE_PROCESS=true`:

```go
pkg := captcha.New()
rec := captchatest.Record(pkg)
client := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{pkg}},
	laraveltest.Env(map[string]string{"CAPTCHA_SINGLE_PROCESS": "true"}))

client.Get("/captcha/default").AssertOK()
client.Post("/contact", url.Values{
	"message": {"Hello"},
	"captcha": {rec.Answer(t, "default")},
}).AssertRedirect("/thanks")
```

- `rec.Answer(t, profile)` returns the answer of the most recent session image for `profile` (`""` means `"default"`).
- If no challenge has been issued for that profile yet, `rec.Answer` fails the test immediately.

## Answer a keyed API challenge

For JSON endpoints protected by `captcha.Keyed()`, fetch `/captcha/api/{profile}` first, decode the returned `key`, and look up the matching answer with `rec.AnswerFor(t, key)`:

```go
res := client.GetJSON("/captcha/api/default").AssertOK()
var ch struct {
	Key string `json:"key"`
	Img string `json:"img"`
}
if err := json.Unmarshal([]byte(res.Body), &ch); err != nil {
	t.Fatal(err)
}

client.PostJSON("/api/submit", map[string]string{
	"captcha":     rec.AnswerFor(t, ch.Key),
	"captcha_key": ch.Key,
}).AssertOK()
```

## Test wrong answers and single-use consumption

Because default profiles allow one attempt (`Attempts: 1`), submit a wrong string to verify rejection and confirm that replaying the previously recorded answer also fails once the challenge has been spent:

```go
res := client.GetJSON("/captcha/api/default").AssertOK()
var ch struct {
	Key string `json:"key"`
}
if err := json.Unmarshal([]byte(res.Body), &ch); err != nil {
	t.Fatal(err)
}
answer := rec.AnswerFor(t, ch.Key)

client.PostJSON("/api/submit", map[string]string{
	"captcha":     "wrong-answer",
	"captcha_key": ch.Key,
}).AssertUnprocessable() // fails validation and spends the single attempt

client.PostJSON("/api/submit", map[string]string{
	"captcha":     answer,
	"captcha_key": ch.Key,
}).AssertUnprocessable() // challenge is already consumed; client must fetch a new key
```

## Parallel tests and production safety

Build a fresh `captcha.New()` package value for each test application. A recorder only observes answers issued by its own `*captcha.Captcha` instance, so `t.Parallel()` tests never read each other's answers. Production code without a registered recorder never keeps plaintext answers in memory.

## Next steps

- Configure session forms and keyed JSON endpoints in [Forms and keyed challenges](forms-and-keyed.md).
- Copy full runnable test and handler examples from the [Cookbook](cookbook.md).
- Look up `Verdict` values and store errors in [Troubleshooting](troubleshooting.md).
