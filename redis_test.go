package captcha_test

import (
	"crypto/rand"
	"os"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"

	captcha "github.com/bowerbird-si/laravel-go-captcha"
	"github.com/bowerbird-si/laravel-go-captcha/captchatest"
)

func TestTwoInstancesPassOnceRedis(t *testing.T) {
	url := os.Getenv("CAPTCHA_TEST_REDIS_URL")
	if url == "" {
		t.Skip("set CAPTCHA_TEST_REDIS_URL to run the Redis test")
	}

	// Each app opens its own Redis client. Only the cache namespace and
	// verifier key are shared. Short-lived keys need no database flush.
	env := laraveltest.Env(map[string]string{
		"CACHE_STORE":      "redis",
		"CACHE_PREFIX":     "captcha_test_" + rand.Text() + ":",
		"REDIS_URL":        url,
		"APP_KEY":          testKey,
		"CAPTCHA_THROTTLE": "0",
		"CAPTCHA_FAILURES": "0",
	})
	issuer := captcha.New()
	rec := captchatest.Record(issuer)
	a := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{issuer}}, env)
	b := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{captcha.New()}}, env)
	if failures := assertTwoInstancesPassOnce(t, a, b, rec); failures != 0 {
		t.Fatalf("%d Redis checks had store errors", failures)
	}
}
