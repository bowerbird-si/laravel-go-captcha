// Package captchatest helps tests answer captchas without reading images.
package captchatest

import (
	"sync"
	"testing"

	"go.laravel.com/laraveltest"

	captcha "github.com/bowerbird-si/laravel-go-captcha"
)

// Disable turns the captcha off in one test application: every rule passes.
func Disable() laraveltest.Option {
	return laraveltest.Env(map[string]string{"CAPTCHA_DISABLE": "true"})
}

// Recorder keeps the answers one package instance issued. Build a fresh
// package per test application, so parallel tests can't read each other's
// answers.
type Recorder struct {
	mu      sync.Mutex
	answers map[string]string
}

// Record starts recording the answers pkg issues. Pass the same pkg to
// laravel.Options.Packages.
func Record(pkg *captcha.Captcha) *Recorder {
	rec := &Recorder{answers: map[string]string{}}
	pkg.RecordAnswers(func(key, answer string) {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		rec.answers[key] = answer
	})

	return rec
}

// Answer returns the answer of the latest session image for profile ("" means
// "default"), failing the test when none was issued.
func (rec *Recorder) Answer(t testing.TB, profile string) string {
	t.Helper()
	if profile == "" {
		profile = "default"
	}

	return rec.get(t, "session:"+profile)
}

// AnswerFor returns the answer of the keyed challenge key.
func (rec *Recorder) AnswerFor(t testing.TB, key string) string {
	t.Helper()

	return rec.get(t, key)
}

func (rec *Recorder) get(t testing.TB, key string) string {
	t.Helper()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	answer, ok := rec.answers[key]
	if !ok {
		t.Fatalf("captchatest: no captcha was issued for %q", key)
	}

	return answer
}
