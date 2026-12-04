package captcha_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"

	captcha "github.com/bowerbird-si/laravel-go-captcha"
	"github.com/bowerbird-si/laravel-go-captcha/captchatest"
)

// postgresURL is a scratch database for the database tests, such as
// postgres:///laravel_go_captcha_test?host=/var/run/postgresql. Without it
// the Postgres tests are skipped.
func postgresURL(t *testing.T) string {
	url := os.Getenv("CAPTCHA_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("set CAPTCHA_TEST_POSTGRES_URL to run the Postgres tests")
	}

	return url
}

// dbApp builds an application whose challenges live in the database cache at
// url. Several apps built with the same url and key act as several processes.
func dbApp(t *testing.T, url, appKey string, changes ...func(*captcha.Config)) (*laraveltest.Client, *captchatest.Recorder) {
	t.Helper()
	pkg := newTestCaptcha(changes...)
	rec := captchatest.Record(pkg)
	client := laraveltest.New(t, laravel.Options{
		Drivers:  []db.Driver{sqlite.Driver, postgres.Driver},
		Packages: []laravel.Package{pkg},
	}, laraveltest.Env(map[string]string{
		"DATABASE_URL":     url,
		"CACHE_STORE":      "database",
		"CACHE_PREFIX":     "captcha_test_",
		"APP_KEY":          appKey,
		"CAPTCHA_THROTTLE": "0",
		"CAPTCHA_FAILURES": "0",
		"APP_ENV":          "testing",
	}))

	return client, rec
}

const testKey = "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

func sqliteURL(t *testing.T) string {
	return "sqlite:" + filepath.Join(t.TempDir(), "cache.db")
}

func createCacheTables(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	ctx := client.Context()
	_, _ = db.Exec(ctx, "drop table if exists cache")
	_, _ = db.Exec(ctx, "drop table if exists cache_locks")
	if err := cache.CreateTables(ctx); err != nil {
		t.Fatal(err)
	}
}

func twoInstancesPassOnce(t *testing.T, url string) {
	t.Helper()
	a, rec := dbApp(t, url, testKey)
	b, _ := dbApp(t, url, testKey)
	createCacheTables(t, a)
	assertTwoInstancesPassOnce(t, a, b, rec)
}

// assertTwoInstancesPassOnce submits one answer 60 times at once through two
// application instances on a shared store. It returns the number of store
// errors, so backends that are expected to answer every check can assert zero.
func assertTwoInstancesPassOnce(t *testing.T, a, b *laraveltest.Client, rec *captchatest.Recorder) int32 {
	t.Helper()
	ch, err := captcha.Issue(a.Context(), "default")
	if err != nil {
		t.Fatal(err)
	}
	answer := rec.AnswerFor(t, ch.Key)

	var passed, failedClosed atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range 60 {
		client := a
		if i%2 == 1 {
			client = b
		}
		wg.Go(func() {
			<-start
			ok, err := captcha.CheckKey(client.Context(), ch.Key, answer, "default")
			switch {
			case err != nil:
				failedClosed.Add(1) // contention or a busy store: the form fails
			case ok:
				passed.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	if passed.Load() != 1 {
		t.Fatalf("passed %d times (%d failed closed), want exactly once", passed.Load(), failedClosed.Load())
	}
	t.Logf("one pass, %d failed closed, the rest refused", failedClosed.Load())
	return failedClosed.Load()
}

func TestTwoInstancesPassOnceSQLite(t *testing.T) {
	twoInstancesPassOnce(t, sqliteURL(t))
}

func TestTwoInstancesPassOncePostgres(t *testing.T) {
	twoInstancesPassOnce(t, postgresURL(t))
}

// A rolled-back transaction around a check must not bring the challenge back.
func TestRollbackKeepsTheChallengeConsumed(t *testing.T) {
	client, rec := dbApp(t, postgresURL(t), testKey)
	createCacheTables(t, client)
	ctx := client.Context()
	ch, err := captcha.Issue(ctx, "default")
	if err != nil {
		t.Fatal(err)
	}
	answer := rec.AnswerFor(t, ch.Key)
	errRollback := errors.New("roll back")
	err = db.Transaction(ctx, func(tx context.Context) error {
		ok, err := captcha.CheckKey(tx, ch.Key, answer, "default")
		if err != nil || !ok {
			t.Fatalf("check inside the transaction: %v %v", ok, err)
		}

		return errRollback
	})
	if !errors.Is(err, errRollback) {
		t.Fatal(err)
	}
	if ok, err := captcha.CheckKey(ctx, ch.Key, answer, "default"); ok || err != nil {
		t.Fatalf("after the rollback the challenge passed again: %v %v", ok, err)
	}
}

// On SQLite a check inside an open write transaction can't reach the store,
// and fails closed instead of passing.
func TestSQLiteCheckInsideTransactionFailsClosed(t *testing.T) {
	client, rec := dbApp(t, sqliteURL(t), testKey)
	createCacheTables(t, client)
	ctx := client.Context()
	ch, err := captcha.Issue(ctx, "default")
	if err != nil {
		t.Fatal(err)
	}
	answer := rec.AnswerFor(t, ch.Key)
	_ = db.Transaction(ctx, func(tx context.Context) error {
		if _, err := db.Exec(tx, "update cache set value = value where key = 'none'"); err != nil {
			return err
		}
		ok, err := captcha.CheckKey(tx, ch.Key, answer, "default")
		if ok || err == nil {
			t.Fatalf("a check inside a SQLite write transaction passed: %v %v", ok, err)
		}
		t.Logf("failed closed: %v", err)

		return errors.New("roll back")
	})
	// Outside the transaction, the challenge is still open.
	if ok, err := captcha.CheckKey(ctx, ch.Key, answer, "default"); !ok || err != nil {
		t.Fatalf("after the transaction: %v %v", ok, err)
	}
}
