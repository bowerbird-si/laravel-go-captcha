package captcha_test

import (
	"crypto/rand"
	"os"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"

	"github.com/bowerbird-si/laravel-go-captcha/captchatest"
)

func redisEnv(t *testing.T) laraveltest.Option {
	t.Helper()
	url := os.Getenv("CAPTCHA_TEST_REDIS_URL")
	if url == "" {
		t.Skip("set CAPTCHA_TEST_REDIS_URL to run the Redis test")
	}

	// Each app opens its own Redis client. Only the cache namespace and
	// verifier key are shared. Short-lived keys need no database flush.
	return laraveltest.Env(map[string]string{
		"CACHE_STORE":      "redis",
		"CACHE_PREFIX":     "captcha_test_" + rand.Text() + ":",
		"REDIS_URL":        url,
		"APP_KEY":          testKey,
		"CAPTCHA_THROTTLE": "0",
		"CAPTCHA_FAILURES": "0",
	})
}

func TestTwoInstancesPassOnceRedis(t *testing.T) {
	env := redisEnv(t)
	issuer := newTestCaptcha()
	rec := captchatest.Record(issuer)
	a := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{issuer}}, env)
	b := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{newTestCaptcha()}}, env)
	if failures := assertTwoInstancesPassOnce(t, a, b, rec); failures != 0 {
		t.Fatalf("%d Redis checks had store errors", failures)
	}
}

func TestConcurrentFailureLimitRedis(t *testing.T) {
	env := redisEnv(t)
	makeApp := func() *laraveltest.Client {
		return laraveltest.New(t, laravel.Options{
			Packages: []laravel.Package{newTestCaptcha(unlimitedProfile)},
		}, env)
	}
	a, b := makeApp(), makeApp()
	freezeTogether(a, b)
	assertConcurrentFailureLimit(t, a, b)
}
