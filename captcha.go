package captcha

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/rate"
	"go.laravel.com/web"

	"github.com/bowerbird-si/laravel-go-captcha/draw"
	"github.com/bowerbird-si/laravel-go-captcha/internal/challenge"
)

// Captcha is the package and its service. Install it with
// laravel.Options.Packages, and reach it from a context with [From].
type Captcha struct {
	configure   []func(cfg *Config)
	cfg         Config
	renderer    Renderer
	drawing     draw.Renderer
	renderSlots chan struct{}
	storeOnce   sync.Once
	storeErr    error
	rateOnce    sync.Once

	// record, when set by captchatest, receives every issued answer.
	record func(key, answer string)
}

// New returns the package. Each configure function changes the settings after
// the package reads them from the environment.
func New(configure ...func(cfg *Config)) *Captcha {
	return &Captcha{configure: configure}
}

// From returns the Captcha that ctx's application installed.
func From(ctx context.Context) *Captcha {
	return laravel.ServicesOf[*Captcha](ctx)
}

// Config returns the settings the package runs with.
func (c *Captcha) Config() Config {
	return c.cfg
}

// RecordAnswers makes the package report every answer it issues, with the
// keyed challenge id or "session:<profile>" for a session challenge. It is for
// captchatest: production code never calls it, and nothing keeps answers
// otherwise.
func (c *Captcha) RecordAnswers(record func(key, answer string)) {
	c.record = record
}

// UseRenderer replaces PHP's Captcha::create image renderer. Call it before serving requests.
func (c *Captcha) UseRenderer(r Renderer) {
	c.renderer = r
}

// Register installs the package in an application. It builds everything from
// scratch, because Laravel may call it more than once.
func (c *Captcha) Register(app *laravel.Registrar) error {
	env := app.Env()
	cfg := defaultConfig()
	cfg.Disable = env.Bool("CAPTCHA_DISABLE", false)
	cfg.Store = env.String("CAPTCHA_STORE", "")
	cfg.SingleProcess = env.Bool("CAPTCHA_SINGLE_PROCESS", false)
	cfg.Throttle = env.Int("CAPTCHA_THROTTLE", cfg.Throttle)
	cfg.Failures = env.Int("CAPTCHA_FAILURES", cfg.Failures)
	for _, change := range c.configure {
		change(&cfg)
	}
	if err := cfg.validate(); err != nil {
		return err
	}
	if err := checkStoreName(app.Config(), cfg); err != nil {
		return err
	}
	drawing, err := prepareRenderer(cfg)
	if err != nil {
		return fmt.Errorf("captcha: %w", err)
	}
	c.drawing = drawing
	c.renderSlots = make(chan struct{}, cfg.renderLimit())
	c.cfg = cfg
	c.storeOnce = sync.Once{}
	c.storeErr = nil
	c.rateOnce = sync.Once{}

	app.Services(c)
	app.ViewFuncs(c.viewFuncs)
	app.Assets("captcha", refreshAssets)
	app.Errors(web.Errors{DontFlash: []string{cfg.Field, cfg.KeyField}})
	if !cfg.Disable {
		if cfg.Failures > 0 || cfg.Throttle > 0 {
			// Keep the trusted client IP in the underlying context for
			// validators and callers that pass r.Context().
			app.Middleware(func(m *laravel.Middleware) {
				m.Global.Append(web.MiddlewareFunc(captureClient))
			})
		}
		c.routes(app)
	}

	return nil
}

// checkStoreName refuses stores that can't keep challenges safely, by name.
// The resolved backend is checked again on first use.
func checkStoreName(app *config.Config, cfg Config) error {
	name := cmp.Or(cfg.Store, app.Cache.Store)
	switch name {
	case "discard":
		return errors.New("captcha: the discard cache store keeps nothing, so challenges can't be checked: set CAPTCHA_STORE to a shared store such as redis or database")
	case "failover":
		return errors.New("captcha: the failover cache store may use a different backend for each operation, so a challenge could pass twice: set CAPTCHA_STORE to redis or database")
	case "memory":
		if !cfg.SingleProcess {
			return errors.New("captcha: the memory cache store isn't shared between processes: set CAPTCHA_STORE to redis or database, or CAPTCHA_SINGLE_PROCESS=true if the application runs exactly one process")
		}
	case "database":
		if app.App.Env == config.Production && sqliteCache(app) {
			return errors.New("captcha: in production, a SQLite database cache on the default connection waits on the application's own write transactions: give the cache its own file with DB_CACHE_CONNECTION, or use redis")
		}
	case "redis":
	default:
		if !cfg.TrustStore {
			return fmt.Errorf("captcha: the cache store %q isn't known to be shared with an atomic compare-and-swap: set Config.TrustStore if it is", name)
		}
	}

	return nil
}

func sqliteCache(app *config.Config) bool {
	if app.Cache.Connection != "" {
		return false
	}
	url := app.Database.URL
	if app.Database.Default != "" {
		url = app.Database.Connections[app.Database.Default].URL
	}

	return len(url) >= 7 && url[:7] == "sqlite:"
}

// store returns the challenge store, bound outside the caller's transaction
// and reading from the writer, with a bounded wait. Call the returned cancel
// when done.
func (c *Captcha) store(ctx context.Context) (challenge.Store, context.Context, context.CancelFunc, error) {
	ch := cache.From(ctx)
	if c.cfg.Store != "" {
		ch = cache.Use(c.cfg.Store).Resolve(ctx)
	}
	c.storeOnce.Do(func() { c.storeErr = c.checkBackend(ch.Store()) })
	if c.storeErr != nil {
		return nil, nil, nil, c.storeErr
	}
	bound, cancel := context.WithTimeout(db.ReadFromWriter(db.TrackWrites(db.Outside(ctx))), 2*time.Second)

	return challenge.CacheStore{Cache: ch}, bound, cancel, nil
}

func (c *Captcha) checkBackend(s cache.Store) error {
	switch s.(type) {
	case cache.DiscardStore, *cache.DiscardStore, *cache.FailoverStore:
		return errors.New("captcha: the challenge store resolved to a discard or failover store; challenges can't be kept safely")
	case *cache.MemoryStore:
		if !c.cfg.SingleProcess {
			return errors.New("captcha: the challenge store resolved to process-local memory; set CAPTCHA_SINGLE_PROCESS=true only if the application runs exactly one process")
		}
	}

	return nil
}

// appKeys returns the application keys, newest first.
func appKeys(ctx context.Context) ([][]byte, error) {
	enc, err := crypt.From(ctx)
	if err != nil {
		return nil, fmt.Errorf("captcha: %w", err)
	}

	return enc.Keys(), nil
}

// profile returns the named profile, with "" meaning "default".
func (c *Captcha) profile(name string) (string, Profile, bool) {
	name = cmp.Or(name, "default")
	p, ok := c.cfg.Profiles[name]

	return name, p, ok
}

// ErrUnknownProfile is returned for a profile that isn't configured.
var ErrUnknownProfile = errors.New("captcha: unknown profile")

// Challenge is an issued keyed challenge: its id for the client, and its
// image.
type Challenge struct {
	// Key is the opaque id the client sends back in the key field.
	Key string `json:"key"`
	// Profile is the profile it was issued for.
	Profile string `json:"-"`
	// Sensitive reports whether the answer keeps its case.
	Sensitive bool `json:"sensitive"`
	// Image is the JPEG.
	Image []byte `json:"-"`
}

// DataURI returns the image as a data: URI.
func (ch Challenge) DataURI() string {
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(ch.Image)
}

// NoStore marks a response that carries this challenge as not cacheable, so
// one challenge never reaches several visitors.
func (ch Challenge) NoStore(res *web.Response) *web.Response {
	res.Header.Set("Cache-Control", "no-store")

	return res
}

// Issue creates a keyed challenge for profile and draws it. It never touches
// the session. The issuance limit applies.
func Issue(ctx context.Context, profile string) (Challenge, error) {
	return From(ctx).Issue(ctx, profile)
}

// Issue creates a keyed challenge for profile and draws it.
func (c *Captcha) Issue(ctx context.Context, profile string) (Challenge, error) {
	name, p, ok := c.profile(profile)
	if !ok {
		return Challenge{}, fmt.Errorf("%w %q", ErrUnknownProfile, name)
	}
	if err := c.limitIssue(ctx); err != nil {
		return Challenge{}, err
	}
	text, answer := generate(p, c.cfg.Characters)
	img, err := c.render(ctx, name, p, text)
	if err != nil {
		return Challenge{}, err
	}
	var rec challenge.Record
	err = c.withStore(ctx, func(s challenge.Store, sctx context.Context, keys [][]byte) error {
		var err error
		rec, err = c.create(sctx, s, keys[0], challenge.Keyed, "", name, p, answer, date.Now(ctx))

		return err
	})
	if err != nil {
		return Challenge{}, err
	}
	if c.record != nil {
		c.record(rec.ID, answer)
	}

	return Challenge{Key: rec.ID, Profile: name, Sensitive: p.Sensitive, Image: img}, nil
}

func (c *Captcha) create(ctx context.Context, s challenge.Store, appKey []byte, mode challenge.Mode, sessionID, name string, p Profile, answer string, now time.Time) (challenge.Record, error) {
	lifetime := p.Expire
	if lifetime == NoDeadline {
		lifetime = c.cfg.NoDeadlineLifetime
	}
	in := challenge.Issue{Mode: mode, Profile: name, Answer: answer, Sensitive: p.Sensitive, Max: p.Attempts, Lifetime: lifetime}
	if mode == challenge.Session {
		return challenge.Create(ctx, s, func(string) string { return sessionKey(sessionID, name) }, appKey, in, now)
	}
	for range 3 { // a fresh 128-bit id practically never collides
		rec, err := challenge.Create(ctx, s, keyedKey, appKey, in, now)
		if !errors.Is(err, challenge.ErrExists) {
			return rec, err
		}
	}

	return challenge.Record{}, errors.New("captcha: could not allocate a challenge id")
}

func (c *Captcha) withStore(ctx context.Context, run func(s challenge.Store, sctx context.Context, keys [][]byte) error) error {
	keys, err := appKeys(ctx)
	if err != nil {
		return err
	}
	s, sctx, cancel, err := c.store(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	err = run(s, sctx, keys)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return fmt.Errorf("captcha: the challenge store didn't answer within 2 seconds; on SQLite, check the captcha before db.Transaction, or give the cache its own connection: %w", err)
	}

	return err
}

func keyedKey(id string) string { return "captcha:k:" + id }

// sessionKey names a session's challenge record for a profile. The session
// id is hashed, so the cache never holds a usable session id.
func sessionKey(sessionID, profile string) string {
	sum := sha256.Sum256([]byte(sessionID))

	return "captcha:s:" + hex.EncodeToString(sum[:16]) + ":" + profile
}

// sessionMarker is the session key that holds each profile's current
// challenge id: a generation marker, never the verifier.
const sessionMarker = "captcha"

type clientKey struct{}

func captureClient(r *web.Request, next web.Next) *web.Response {
	return next(r.WithContext(context.WithValue(r.Context(), clientKey{}, r.IP())))
}

// client names the requester for the limits: the IP address when ctx is a
// request, else one shared bucket.
func client(ctx context.Context) string {
	if r, ok := ctx.(*web.Request); ok {
		return r.IP()
	}
	if ip, ok := ctx.Value(clientKey{}).(string); ok {
		return ip
	}

	return "global"
}

func (c *Captcha) warnLocalRateStore(ctx context.Context) {
	c.rateOnce.Do(func() {
		if config.From(ctx).App.Env == config.Production {
			if _, local := cache.From(ctx).Store().(*cache.MemoryStore); local {
				slog.WarnContext(ctx, "captcha: rate limits use a process-local cache; set CACHE_STORE to a shared store if the application runs multiple processes")
			}
		}
	})
}

func (c *Captcha) limitIssue(ctx context.Context) error {
	if c.cfg.Throttle == 0 {
		return nil
	}
	c.warnLocalRateStore(ctx)
	return recordIssuance(ctx, c.cfg.Throttle)
}

// Verdict re-exports the outcome of a check for callers that want detail.
type Verdict = challenge.Verdict

// CheckOption changes what a check requires.
type CheckOption func(*checkOptions)

type checkOptions struct{ profile string }

// WithProfile makes a check require a challenge of the named profile.
func WithProfile(name string) CheckOption {
	return func(o *checkOptions) { o.profile = name }
}

// ErrTooManyFailures is returned when a client gave too many wrong answers.
var ErrTooManyFailures = errors.New("captcha: too many wrong answers; try again in a minute")

// Check answers r's session challenge (PHP's captcha_check). Without
// WithProfile it requires the "default" profile.
func Check(r *web.Request, value string, opts ...CheckOption) (bool, error) {
	v, err := From(r).CheckSession(r, value, opts...)

	return v.Kind == challenge.Passed, err
}

// CheckKey answers a keyed challenge (PHP's captcha_api_check).
func CheckKey(ctx context.Context, key, value, profile string) (bool, error) {
	v, err := From(ctx).CheckKeyed(ctx, key, value, profile)

	return v.Kind == challenge.Passed, err
}

// CheckSession answers r's session challenge and returns the verdict.
func (c *Captcha) CheckSession(r *web.Request, value string, opts ...CheckOption) (Verdict, error) {
	var o checkOptions
	for _, opt := range opts {
		opt(&o)
	}
	name := cmp.Or(o.profile, "default")
	if !r.HasSession() {
		return Verdict{}, fmt.Errorf("captcha: %s %s has no session: session captchas need the web middleware group (StartSession)", r.Method, r.URL.Path)
	}
	marker, _ := r.Session().Value[map[string]string](sessionMarker)
	id := marker[name]
	if id == "" {
		if others := slices.Sorted(maps.Keys(marker)); len(others) > 0 {
			slog.DebugContext(r, "captcha: no challenge for the profile the rule requires, but one for another profile; name the profile in the rule",
				"required", name, "pending", others)
		}

		return Verdict{Kind: challenge.Missing}, nil
	}
	v, err := c.check(r, sessionKey(r.Session().ID(), name), challenge.Expect{Mode: challenge.Session, Profile: name, ID: id}, value)
	if err != nil {
		return v, err
	}
	switch v.Kind {
	case challenge.Passed, challenge.Missing, challenge.Expired, challenge.Exhausted:
		delete(marker, name)
		if len(marker) == 0 {
			r.Session().Forget(sessionMarker)
		} else {
			r.Session().Put(sessionMarker, marker)
		}
	}

	return v, nil
}

// CheckKeyed answers the keyed challenge key for profile ("" means
// "default") and returns the verdict.
func (c *Captcha) CheckKeyed(ctx context.Context, key, value, profile string) (Verdict, error) {
	if !challenge.ValidID(key) {
		return Verdict{Kind: challenge.Missing}, nil
	}

	return c.check(ctx, keyedKey(key), challenge.Expect{Mode: challenge.Keyed, Profile: cmp.Or(profile, "default")}, value)
}

func (c *Captcha) check(ctx context.Context, key string, want challenge.Expect, value string) (Verdict, error) {
	failures := "captcha:fail:" + want.Profile + ":" + client(ctx)
	if c.cfg.Failures > 0 {
		c.warnLocalRateStore(ctx)
		if _, err := rate.Check(ctx, failures, rate.PerMinute(c.cfg.Failures)); err != nil {
			var tooMany *rate.TooManyAttemptsError
			if errors.As(err, &tooMany) {
				return Verdict{}, ErrTooManyFailures
			}

			return Verdict{}, err
		}
	}
	var v Verdict
	err := c.withStore(ctx, func(s challenge.Store, sctx context.Context, keys [][]byte) error {
		var err error
		v, err = challenge.Check(sctx, s, key, keys, want, value, func() time.Time { return date.Now(ctx) })

		return err
	})
	if err == nil && v.Kind != challenge.Passed && c.cfg.Failures > 0 {
		err = rate.Hit(ctx, failures, rate.PerMinute(c.cfg.Failures))
	}

	return v, err
}

// issueSession creates r's session challenge for profile, replacing the
// previous one, and records its id in the session.
func (c *Captcha) issueSession(r *web.Request, name string, p Profile) ([]byte, error) {
	if err := c.limitIssue(r); err != nil {
		return nil, err
	}
	text, answer := generate(p, c.cfg.Characters)
	img, err := c.render(r, name, p, text)
	if err != nil {
		return nil, err
	}
	var rec challenge.Record
	err = c.withStore(r, func(s challenge.Store, sctx context.Context, keys [][]byte) error {
		var err error
		rec, err = c.create(sctx, s, keys[0], challenge.Session, r.Session().ID(), name, p, answer, date.Now(r))

		return err
	})
	if err != nil {
		return nil, err
	}
	marker, _ := r.Session().Value[map[string]string](sessionMarker)
	if marker == nil {
		marker = map[string]string{}
	}
	marker[name] = rec.ID
	r.Session().Put(sessionMarker, marker)
	if c.record != nil {
		c.record("session:"+name, answer)
	}

	return img, nil
}
