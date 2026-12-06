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
	"os"
	"slices"
	"sync"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/redis"
	"go.laravel.com/schedule"
	"go.laravel.com/web"

	"github.com/bowerbird-si/laravel-go-captcha/draw"
	"github.com/bowerbird-si/laravel-go-captcha/internal/challenge"
)

// Captcha is the package and its service. Install it with
// laravel.Options.Packages, and reach it from a context with [From].
type Captcha struct {
	configure   []func(cfg *Config)
	cfg         Config
	drawing     draw.Renderer
	renderSlots chan struct{}
	store       *cache.Cache
	storeErr    error
	storeOnce   sync.Once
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

type webRequestKey struct{}

func requestFrom(ctx context.Context) *web.Request {
	r, _ := ctx.Value(webRequestKey{}).(*web.Request)
	return r
}

// Config returns a copy of the active settings, corresponding to PHP's
// config/captcha.php. The renderer and filesystem are shared dependencies.
func (c *Captcha) Config() Config {
	return snapshotConfig(c.cfg)
}

func snapshotConfig(cfg Config) Config {
	cfg.Characters = slices.Clone(cfg.Characters)
	cfg.Fonts = slices.Clone(cfg.Fonts)
	cfg.Backgrounds = slices.Clone(cfg.Backgrounds)
	cfg.Profiles = maps.Clone(cfg.Profiles)
	for name, p := range cfg.Profiles {
		cfg.Profiles[name] = snapshotProfile(p)
	}
	return cfg
}

func snapshotProfile(p Profile) Profile {
	p.Characters = slices.Clone(p.Characters)
	p.FontColors = slices.Clone(p.FontColors)
	p.Fonts = slices.Clone(p.Fonts)
	p.Backgrounds = slices.Clone(p.Backgrounds)
	return p
}

// RecordAnswers makes the package report every answer it issues, with the
// keyed challenge id or "session:<profile>" for a session challenge. It is for
// captchatest: production code never calls it, and nothing keeps answers
// otherwise.
func (c *Captcha) RecordAnswers(record func(key, answer string)) {
	c.record = record
}

// Register installs the package in an application. It builds everything from
// scratch, because Laravel may call it more than once.
func (c *Captcha) Register(app *laravel.Registrar) error {
	env := app.Env()
	requested := defaultConfig()
	requested.Disable = env.Bool("CAPTCHA_DISABLE", false)
	requested.Store = env.String("CAPTCHA_STORE", "")
	requested.SingleProcess = env.Bool("CAPTCHA_SINGLE_PROCESS", false)
	requested.Throttle = env.Int("CAPTCHA_THROTTLE", requested.Throttle)
	requested.Failures = env.Int("CAPTCHA_FAILURES", requested.Failures)
	for _, change := range c.configure {
		change(&requested)
	}
	if err := requested.validate(); err != nil {
		return err
	}
	cfg := snapshotConfig(requested)
	c.cfg = cfg
	c.store, c.storeErr = nil, nil
	c.storeOnce = sync.Once{}
	c.drawing = nil
	c.renderSlots = nil
	c.rateOnce = sync.Once{}

	if !cfg.Disable {
		if cfg.Renderer == nil {
			drawing, err := prepareRenderer(cfg)
			if err != nil {
				return fmt.Errorf("captcha: %w", err)
			}
			c.drawing = drawing
		}
		c.renderSlots = make(chan struct{}, cfg.renderLimit())
		app.Schedule(c.resolveStoreAtStartup)
		c.routes(app)
	}

	app.Services(c)
	app.ViewFuncs(c.viewFuncs)
	app.Assets("captcha", refreshAssets)
	app.Errors(web.Errors{DontFlash: []string{
		cfg.Field, "*." + cfg.Field, "*.*." + cfg.Field,
		cfg.KeyField, "*." + cfg.KeyField, "*.*." + cfg.KeyField,
	}})
	app.Middleware(func(m *laravel.Middleware) {
		m.Global.Prepend(web.MiddlewareFunc(captureCaptchaInput))
		m.Web.Append(web.MiddlewareFunc(scrubCaptchaInput))
	})
	if !cfg.Disable && (cfg.Throttle > 0 || cfg.Failures > 0) {
		// Keep the trusted client IP in the underlying context for
		// validators and callers that pass r.Context().
		app.Middleware(func(m *laravel.Middleware) {
			m.Global.Append(web.MiddlewareFunc(captureClient))
		})
	}

	return nil
}

// Laravel builds its caches after Register. Schedule definition runs once
// during laravel.New, with the resolved application in scope. Use schedule
// validation to abort startup on frameworks without a fallible boot hook.
func (c *Captcha) resolveStoreAtStartup(ctx context.Context, s *schedule.Schedule) {
	if _, err := c.challengeCache(ctx); err != nil {
		s.Call(err.Error(), nil).Cron("")
	}
}

func (c *Captcha) challengeCache(ctx context.Context) (*cache.Cache, error) {
	c.storeOnce.Do(func() {
		c.store, c.storeErr = resolveCache(ctx, c.cfg.Store)
		if c.storeErr == nil {
			c.storeErr = c.checkBackend(ctx, c.store.Store())
		}
	})
	return c.store, c.storeErr
}

func resolveCache(ctx context.Context, name string) (store *cache.Cache, err error) {
	if name == "" {
		return cache.From(ctx), nil
	}
	// Named cache resolution panics for an unknown or unavailable store.
	defer func() {
		if failed := recover(); failed != nil {
			err = fmt.Errorf("captcha: cannot resolve CAPTCHA_STORE %q: %v", name, failed)
		}
	}()

	return cache.Use(name).Resolve(ctx), nil
}

// cacheContext bounds cache operations, keeps them outside the caller's
// transaction, and reads from the writer.
func cacheContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(db.ReadFromWriter(db.TrackWrites(db.Outside(ctx))), 2*time.Second)
}

func (c *Captcha) checkBackend(ctx context.Context, s cache.Store) error {
	switch s.(type) {
	case cache.DiscardStore, *cache.DiscardStore:
		return errors.New("captcha: the discard cache store keeps nothing")
	case *cache.FailoverStore:
		return errors.New("captcha: the failover cache store may use a different backend for each operation")
	case *cache.MemoryStore:
		if !c.cfg.SingleProcess {
			return errors.New("captcha: the memory cache store isn't shared between processes: set CAPTCHA_SINGLE_PROCESS=true only if the application runs exactly one process")
		}
	case *redis.CacheStore:
	case *cache.DatabaseStore:
		if config.From(ctx).App.Env == config.Production {
			return checkSQLiteCache(ctx, c.cfg.TrustStore)
		}
	default:
		if !c.cfg.TrustStore {
			return fmt.Errorf("captcha: the resolved cache store %T needs Config.TrustStore to confirm it is shared and supports atomic compare-and-swap and counters", s)
		}
	}

	return nil
}

func checkSQLiteCache(ctx context.Context, trustStore bool) error {
	appDB := db.From(ctx)
	cacheDB := appDB
	if name := config.From(ctx).Cache.Connection; name != "" {
		cacheDB = db.From(db.Connection(ctx, name))
	}
	if cacheDB.Dialect() != db.SQLite {
		return nil
	}
	ctx, cancel := cacheContext(ctx)
	defer cancel()
	cacheFile, err := sqliteMainFile(ctx, cacheDB)
	if err != nil {
		return err
	}
	if cacheFile == "" {
		return errors.New("captcha: in production, a SQLite cache needs a database file; in-memory and temporary databases are process-local")
	}
	if appDB.Dialect() == db.SQLite {
		appFile, err := sqliteMainFile(ctx, appDB)
		if err != nil {
			return err
		}
		same, err := sameFile(cacheFile, appFile)
		if err != nil {
			return fmt.Errorf("captcha: verifying SQLite database file identity: %w", err)
		}
		if same {
			return errors.New("captcha: in production, a SQLite cache must use a different file from the application's default database: set DB_CACHE_CONNECTION or use redis")
		}
	}
	// The configured connection can differ from an injected store's actual
	// connection, which DatabaseStore doesn't expose (laravel/go-framework#436).
	if !trustStore {
		return errors.New("captcha: in production, a database cache configured with SQLite needs Config.TrustStore to confirm the resolved store uses a separate database file")
	}
	return nil
}

func sqliteMainFile(ctx context.Context, conn *db.DB) (string, error) {
	type databaseFile struct {
		Name string
		File string
	}
	files, err := db.Select[databaseFile](conn.Writer().Context(ctx), "PRAGMA database_list")
	if err != nil {
		return "", fmt.Errorf("captcha: finding the SQLite database file: %w", err)
	}
	for _, f := range files {
		if f.Name == "main" {
			return f.File, nil
		}
	}
	return "", errors.New("captcha: SQLite reported no main database")
}

func sameFile(a, b string) (bool, error) {
	first, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	second, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	return os.SameFile(first, second), nil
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

// Issue creates a keyed challenge for profile and draws it. It returns
// an error when captcha is disabled.
func (c *Captcha) Issue(ctx context.Context, profile string) (Challenge, error) {
	if c.cfg.Disable {
		return Challenge{}, errors.New("captcha: disabled")
	}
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
	ch, err := c.challengeCache(ctx)
	if err != nil {
		return err
	}
	sctx, cancel := cacheContext(ctx)
	defer cancel()
	err = run(challenge.CacheStore{Cache: ch}, sctx, keys)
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

func (c *Captcha) warnLocalRateStore(ctx context.Context, ch *cache.Cache) {
	c.rateOnce.Do(func() {
		if config.From(ctx).App.Env == config.Production {
			if _, local := ch.Store().(*cache.MemoryStore); local {
				slog.WarnContext(ctx, "captcha: rate limits use a process-local cache; set CAPTCHA_STORE to a shared store if the application runs multiple processes")
			}
		}
	})
}

func (c *Captcha) limitIssue(ctx context.Context) error {
	if c.cfg.Throttle == 0 {
		return nil
	}
	ch, err := c.challengeCache(ctx)
	if err != nil {
		return err
	}
	c.warnLocalRateStore(ctx, ch)
	return recordIssuance(ctx, ch, c.cfg.Throttle)
}

// Kind is the outcome of a check, extending PHP's boolean check result.
type Kind challenge.Kind

const (
	// Passed means the correct answer consumed the challenge.
	Passed Kind = Kind(challenge.Passed)
	// Wrong means an incorrect answer used an attempt.
	Wrong Kind = Kind(challenge.Wrong)
	// Exhausted means the challenge has no attempts left.
	Exhausted Kind = Kind(challenge.Exhausted)
	// Expired means the record was found after its deadline.
	Expired Kind = Kind(challenge.Expired)
	// Missing means no current challenge was found.
	Missing Kind = Kind(challenge.Missing)
	// ProfileMismatch means the keyed challenge belongs to another profile.
	ProfileMismatch Kind = Kind(challenge.ProfileMismatch)
)

// String returns the readable name of a check outcome.
func (k Kind) String() string {
	if k < Missing || k > ProfileMismatch {
		return fmt.Sprintf("Kind(%d)", k)
	}
	return challenge.Kind(k).String()
}

// Verdict is the committed outcome of a check, extending PHP's boolean result.
type Verdict struct {
	Kind Kind
	// Remaining is the attempts left after Wrong, or -1 when unlimited.
	Remaining int
}

// ErrContended means concurrent changes prevented a check from committing.
// PHP's check has no equivalent error.
var ErrContended = challenge.ErrContended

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

	return v.Kind == Passed, err
}

// CheckKey answers a keyed challenge (PHP's captcha_api_check).
func CheckKey(ctx context.Context, key, value, profile string) (bool, error) {
	v, err := From(ctx).CheckKeyed(ctx, key, value, profile)

	return v.Kind == Passed, err
}

// CheckSession answers r's session challenge and returns the verdict.
// When captcha is disabled it returns [Missing] without using the session.
func (c *Captcha) CheckSession(r *web.Request, value string, opts ...CheckOption) (Verdict, error) {
	if c.cfg.Disable {
		return Verdict{Kind: Missing}, nil
	}
	var o checkOptions
	for _, opt := range opts {
		opt(&o)
	}
	name, _, ok := c.profile(o.profile)
	if !ok {
		return Verdict{}, fmt.Errorf("%w %q", ErrUnknownProfile, name)
	}
	if !r.HasSession() {
		return Verdict{}, fmt.Errorf("captcha: %s %s has no session: session captchas need the web middleware group (StartSession)", r.Method, r.URL.Path)
	}

	return c.withFailureReservation(r, name, func() (Verdict, error) {
		return c.checkSession(r, name, value)
	})
}

func (c *Captcha) checkSession(r *web.Request, name, value string) (Verdict, error) {
	marker, _ := r.Session().Value[map[string]string](sessionMarker)
	// A concurrent request can persist an older cookie that has no marker.
	// Bind the fallback to the first record read for this session and profile.
	id := marker[name]
	result, err := c.check(r, sessionKey(r.Session().ID(), name), challenge.Expect{Mode: challenge.Session, Profile: name, ID: id}, value)
	v := Verdict{Kind: Kind(result.Kind), Remaining: result.Remaining}
	if err != nil {
		return v, err
	}
	// Keep an older generation marker so retries with that cookie fail too.
	if result.Stale() {
		return v, nil
	}
	switch v.Kind {
	case Passed, Missing, Expired, Exhausted:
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
// "default") and returns the verdict. When disabled it returns [Missing]
// without looking up the key.
func (c *Captcha) CheckKeyed(ctx context.Context, key, value, profile string) (Verdict, error) {
	if c.cfg.Disable {
		return Verdict{Kind: Missing}, nil
	}
	name, _, ok := c.profile(profile)
	if !ok {
		return Verdict{}, fmt.Errorf("%w %q", ErrUnknownProfile, name)
	}

	return c.withFailureReservation(ctx, name, func() (Verdict, error) {
		if !challenge.ValidID(key) {
			return Verdict{Kind: Missing}, nil
		}

		result, err := c.check(ctx, keyedKey(key), challenge.Expect{Mode: challenge.Keyed, Profile: name, ID: key}, value)
		return Verdict{Kind: Kind(result.Kind), Remaining: result.Remaining}, err
	})
}

func (c *Captcha) check(ctx context.Context, key string, want challenge.Expect, value string) (challenge.Verdict, error) {
	var v challenge.Verdict
	err := c.withStore(ctx, func(s challenge.Store, sctx context.Context, keys [][]byte) error {
		var err error
		v, err = challenge.Check(sctx, s, key, keys, want, value, func() time.Time { return date.Now(ctx) })

		return err
	})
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
