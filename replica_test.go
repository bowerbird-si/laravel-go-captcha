package captcha_test

import (
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"

	captcha "github.com/bowerbird-si/laravel-go-captcha"
	"github.com/bowerbird-si/laravel-go-captcha/captchatest"
	"github.com/bowerbird-si/laravel-go-captcha/internal/challenge"
)

func TestCheckReadsWriterWithLaggingReplica(t *testing.T) {
	replicaURL := sqliteURL(t)
	replica, _ := dbApp(t, replicaURL, testKey)
	pkg := newTestCaptcha(func(c *captcha.Config) {
		p := c.Profiles["default"]
		p.Attempts = 2
		c.Profiles["default"] = p
	})
	rec := captchatest.Record(pkg)
	app := laraveltest.New(t, laravel.Options{
		Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{pkg},
	}, laraveltest.Env(map[string]string{
		"DATABASE_URL":     sqliteURL(t),
		"DB_READ_HOSTS":    "sqlite://" + strings.TrimPrefix(replicaURL, "sqlite:"),
		"CACHE_STORE":      "database",
		"CACHE_PREFIX":     "captcha_test_",
		"APP_KEY":          testKey,
		"CAPTCHA_THROTTLE": "0",
		"CAPTCHA_FAILURES": "0",
	}))
	createCacheTables(t, app)
	createCacheTables(t, replica)

	ctx := app.Context()
	key := issueKey(t, ctx, "default")
	slot := "captcha:k:" + key
	stale := cachedRecord[challenge.Record](t, db.ReadFromWriter(ctx), slot)
	replicaCtx := replica.Context()
	if err := cache.From(replicaCtx).Put(replicaCtx, slot, stale, time.Minute); err != nil {
		t.Fatal(err)
	}
	assertKeyCheck(t, app.Context(), key, "not the answer", "default", challenge.Wrong)

	// A regular cache read from the application sees the replica's stale
	// version. A fresh request doing a captcha check must see the writer.
	ctx = app.Context()
	if got := cachedRecord[challenge.Record](t, ctx, slot); got.Used != 0 {
		t.Fatalf("ordinary cache read reached the writer: used = %d", got.Used)
	}
	answer := rec.AnswerFor(t, key)
	assertKeyCheck(t, ctx, key, answer, "default", challenge.Passed)
	assertKeyCheck(t, ctx, key, answer, "default", challenge.Missing)
}
