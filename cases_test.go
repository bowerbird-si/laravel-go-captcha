package captcha_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"image"
	_ "image/jpeg"
	"maps"
	"net/http"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	captcha "github.com/bowerbird-si/laravel-go-captcha"
	"github.com/bowerbird-si/laravel-go-captcha/assets"
	"github.com/bowerbird-si/laravel-go-captcha/captchatest"
	"github.com/bowerbird-si/laravel-go-captcha/draw"
)

// The PHP scenarios in testdata/conformance/cases run against the Go port.
// Each step's result must equal PHP's ("php"), unless differences.json lists
// the step, in which case it must equal the ports' result ("ports").

type caseFile struct {
	Group string     `json:"group"`
	Cases []caseSpec `json:"cases"`
}

type caseSpec struct {
	ID          string                     `json:"id"`
	Description string                     `json:"description"`
	Config      map[string]json.RawMessage `json:"config"`
	BootConfig  map[string]json.RawMessage `json:"boot_config"`
	FreezeTime  bool                       `json:"freeze_time"`
	Fork        bool                       `json:"fork"`
	Steps       []map[string]json.RawMessage
}

type difference struct {
	Fixture string          `json:"fixture"`
	Step    *int            `json:"step"`
	PHP     json.RawMessage `json:"php"`
	Ports   json.RawMessage `json:"ports"`
}

func TestPHPCases(t *testing.T) {
	var diffs struct {
		Differences []difference `json:"differences"`
	}
	readFixture(t, "differences.json", &diffs)
	ports := map[string]json.RawMessage{}
	for _, d := range diffs.Differences {
		if !strings.HasPrefix(d.Fixture, "cases/") {
			continue
		}
		if d.Step == nil {
			t.Fatalf("%s: a case difference needs a step", d.Fixture)
		}
		ports[fmt.Sprintf("%s/%d", strings.TrimPrefix(d.Fixture, "cases/"), *d.Step)] = d.Ports
	}

	files, _ := filepath.Glob("testdata/conformance/cases/*.json")
	if len(files) == 0 {
		t.Fatal("no cases")
	}
	for _, file := range files {
		var f caseFile
		readFixture(t, "cases/"+filepath.Base(file), &f)
		for _, c := range f.Cases {
			ref := filepath.Base(file) + "#" + c.ID
			t.Run(f.Group+"/"+c.ID, func(t *testing.T) {
				for i := range c.Steps {
					if p, ok := ports[fmt.Sprintf("%s/%d", ref, i)]; ok && sameJSON(t, map[string]bool{"boot_error": true}, p) {
						assertBootError(t, c)

						return
					}
				}
				r := newCaseRun(t, c)
				for i, step := range c.Steps {
					var op string
					_ = json.Unmarshal(step["op"], &op)
					want := step["php"]
					if p, ok := ports[fmt.Sprintf("%s/%d", ref, i)]; ok {
						want = p
					}
					got := r.step(i, op, step)
					if !sameJSON(t, got, want) {
						t.Errorf("step %d %s: go %s, want %s (php %s)", i, op, mustJSON(got), want, step["php"])
					}
				}
			})
		}
	}
}

func TestPHPHelpers(t *testing.T) {
	var fixture struct {
		SrcPattern string `json:"src_pattern"`
		Default    string `json:"src_default_profile"`
		ImgAttrs   struct {
			Attrs map[string]string `json:"attrs"`
		} `json:"img_with_attributes"`
	}
	readFixture(t, "helpers.json", &fixture)
	var diffs struct {
		Differences []difference `json:"differences"`
	}
	readFixture(t, "differences.json", &diffs)
	ports := map[string]json.RawMessage{}
	for _, diff := range diffs.Differences {
		if name, ok := strings.CutPrefix(diff.Fixture, "helpers.json#"); ok {
			ports[name] = diff.Ports
		}
	}

	const appURL = "http://localhost"
	cfg := laraveltest.Config()
	cfg.App.URL = appURL
	client := laraveltest.New(t, laravel.Options{Config: cfg, Packages: []laravel.Package{newTestCaptcha()}},
		laraveltest.Env(map[string]string{"CAPTCHA_SINGLE_PROCESS": "true"}))
	ctx := client.Context()
	for _, profile := range []string{"", "flat"} {
		name := profile
		if name == "" {
			name = fixture.Default
		}
		pattern := strings.NewReplacer("{app_url}", regexp.QuoteMeta(appURL), "{profile}", regexp.QuoteMeta(name)).Replace(fixture.SrcPattern)
		if got := captcha.Src(ctx, profile); !regexp.MustCompile(pattern).MatchString(got) {
			t.Errorf("Src(%q) = %q, want %s", profile, got, pattern)
		}
	}

	var attrs []captcha.Attr
	for _, name := range slices.Sorted(maps.Keys(fixture.ImgAttrs.Attrs)) {
		attrs = append(attrs, captcha.Attr{Name: name, Value: fixture.ImgAttrs.Attrs[name]})
	}
	random := regexp.MustCompile(`\?[A-Za-z0-9]{8}"`)
	def := captcha.Img(ctx, "")
	got := map[string]any{
		"img_default":         random.ReplaceAllString(string(def), `?{random}"`),
		"img_with_attributes": random.ReplaceAllString(string(captcha.Img(ctx, "flat", attrs...)), `?{random}"`),
		"img_return_type":     fmt.Sprintf("%T", def),
	}
	if _, ok := any(def).(template.HTML); ok {
		got["img_return_type"] = "safe_html"
	}
	for name, value := range got {
		want, ok := ports[name]
		if !ok {
			t.Errorf("%s is missing from differences.json", name)
			continue
		}
		if !sameJSON(t, value, want) {
			t.Errorf("%s = %s, want %s", name, mustJSON(value), want)
		}
	}
}

// assertBootError checks that the case's settings stop the application at
// startup, where PHP failed each request instead.
func assertBootError(t *testing.T, c caseSpec) {
	pkg := newTestCaptcha(func(cfg *captcha.Config) { applyProfiles(t, cfg, c.Config) })
	_, err := laravel.New(laravel.Options{
		Packages: []laravel.Package{pkg},
		Env:      config.NewEnv(map[string]string{"APP_KEY": testKey, "CACHE_STORE": "memory", "CAPTCHA_SINGLE_PROCESS": "true"}),
	})
	if err == nil {
		t.Fatal("the application started; want a boot error")
	}
	t.Logf("boot error: %v", err)
}

// applyProfiles adds the case's "captcha.<name>" profiles, each starting from
// the class defaults as in PHP.
func applyProfiles(t *testing.T, cfg *captcha.Config, conf map[string]json.RawMessage) {
	for key, raw := range conf {
		name, ok := strings.CutPrefix(key, "captcha.")
		if !ok || name == "disable" {
			continue
		}
		var settings map[string]json.RawMessage
		if err := json.Unmarshal(raw, &settings); err != nil {
			t.Fatal(err)
		}
		p := captcha.Defaults()
		for k, v := range settings {
			switch k {
			case "length":
				_ = json.Unmarshal(v, &p.Length)
			case "sensitive":
				_ = json.Unmarshal(v, &p.Sensitive)
			case "math":
				_ = json.Unmarshal(v, &p.Math)
			case "fonts":
				if err := json.Unmarshal(v, &p.Fonts); err != nil {
					t.Fatal(err)
				}
				if assets.FS() == nil {
					for i, path := range p.Fonts {
						p.Fonts[i] = strings.Replace(path, "{assets}/", "assets/", 1)
					}
				}
			case "fontsDirectory":
				// PHP enumerates the default directory before applying the profile.
			case "characters":
				var s string
				if json.Unmarshal(v, &s) == nil {
					p.Characters = strings.Split(s, "") // PHP's str_split
				} else {
					var list []any
					_ = json.Unmarshal(v, &list)
					for _, c := range list {
						p.Characters = append(p.Characters, fmt.Sprint(c))
					}
				}
			default:
				t.Fatalf("profile setting %q isn't mapped", k)
			}
		}
		cfg.Profiles[name] = p
	}
}

type caseRun struct {
	t       *testing.T
	client  *laraveltest.Client
	rec     *captchatest.Recorder
	pkg     *captcha.Captcha
	answers map[string]string
	keys    map[string]string
	last    *webtest.Response
	facade  string
}

// checkProfile is the profile a port's check names: the step's "profile",
// which PHP ignores, or "default".
func (r *caseRun) checkProfile(s map[string]json.RawMessage) string {
	if raw, ok := s["profile"]; ok {
		return r.str(raw, "profile")
	}

	return "default"
}

const ruleHeader, profileHeader = "X-Case-Rule", "X-Case-Profile"

// RuleForm is validated with the rule the case names.
type RuleForm struct {
	Captcha    *string `json:"captcha"`
	CaptchaKey string  `json:"captcha_key"`
	Profile    string  `json:"profile"`
}

func (f *RuleForm) Rules(r *web.Request) (validation.Rules, error) {
	var rules []validation.Rule
	for _, name := range strings.Split(r.Header.Get(ruleHeader), "|") {
		switch name {
		case "required":
			rules = append(rules, rule.Required)
		case "captcha":
			rules = append(rules, captcha.Rule(r).Profile(r.Header.Get(profileHeader)))
		case "captcha_api":
			rules = append(rules, captcha.Keyed().Profile(f.Profile))
		default:
			return validation.Rules{}, fmt.Errorf("rule %q is not mapped", name)
		}
	}

	return validation.For(f, rule.Field(&f.Captcha, rules...)), nil
}

func newCaseRun(t *testing.T, c caseSpec) *caseRun {
	disable := false
	for key := range c.Config {
		disable = disable || key == "captcha.disable"
	}
	for key := range c.BootConfig {
		disable = disable || key == "captcha.disable"
	}
	pkg := newTestCaptcha(func(cfg *captcha.Config) {
		applyProfiles(t, cfg, c.Config)
		if c.Fork {
			// The ports' counterpart of the retry fork: a profile that allows
			// retries and has no deadline.
			def := cfg.Profiles["default"]
			def.Attempts, def.Expire = captcha.Unlimited, captcha.NoDeadline
			cfg.Profiles["default"] = def
		}
	})
	env := map[string]string{
		"CACHE_STORE":            "memory",
		"CAPTCHA_SINGLE_PROCESS": "true",
		"CAPTCHA_THROTTLE":       "0",
		"CAPTCHA_FAILURES":       "0",
		"APP_KEY":                testKey,
	}
	if disable {
		env["CAPTCHA_DISABLE"] = "true"
	}
	r := &caseRun{t: t, pkg: pkg, rec: captchatest.Record(pkg), answers: map[string]string{}, keys: map[string]string{}}
	r.client = laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{pkg},
		Routes: laravel.Routes{
			Web: func(route *routing.Router, _ *config.Config) {
				route.Post("/_case/check", func(r *web.Request) *web.Response {
					ok, err := captcha.Check(r, r.FormValue("value"), captcha.WithProfile(r.Header.Get(profileHeader)))
					if err != nil {
						return web.Fail(err)
					}

					return web.JSON(ok)
				})
				route.Post("/_case/rule", func(r *web.Request) *web.Response {
					if _, err := r.Validate[RuleForm](); err != nil {
						return web.Fail(err)
					}

					return web.JSON(true)
				})
				route.Get("/_case/session_has", func(r *web.Request) *web.Response {
					return web.JSON(r.Session().Has("captcha"))
				})
			},
		},
	}, laraveltest.Env(env))
	if c.FreezeTime {
		r.client.Freeze()
	}

	return r
}

func (r *caseRun) str(raw json.RawMessage, field string) string {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		r.t.Fatalf("%s: %s", field, raw)
	}

	return s
}

// value resolves a symbolic value; ok is false for null (a missing field).
func (r *caseRun) value(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, true
	}
	var v struct {
		From      *string `json:"from"`
		Transform string  `json:"transform"`
		Literal   *string `json:"literal"`
		KeyOf     *string `json:"key_of"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		r.t.Fatal(err)
	}
	switch {
	case v.Literal != nil:
		return *v.Literal, true
	case v.KeyOf != nil:
		return r.keys[*v.KeyOf], true
	case v.From != nil:
		answer := r.answers[*v.From]
		switch v.Transform {
		case "":
		case "upper":
			answer = strings.ToUpper(answer)
		case "lower":
			answer = strings.ToLower(answer)
		case "swapcase":
			answer = strings.Map(func(c rune) rune {
				if unicode.IsUpper(c) {
					return unicode.ToLower(c)
				}

				return unicode.ToUpper(c)
			}, answer)
		case "pad":
			answer = "  " + answer + "  "
		default:
			r.t.Fatalf("transform %q isn't mapped", v.Transform)
		}

		return answer, true
	}
	r.t.Fatalf("value %s isn't mapped", raw)

	return "", false
}

func (r *caseRun) step(i int, op string, s map[string]json.RawMessage) any {
	t := r.t
	switch op {
	case "layout":
		name := r.str(s["profile"], "profile")
		p := r.pkg.Config().Profiles[name]
		n := p.Length
		if p.Math {
			// Both operands have fixed digit counts in PHP's expression.
			n = len("10 + 1 = ")
		}
		lefts, _ := draw.Layout(draw.Profile{
			Width: p.Width, Height: p.Height, Length: p.Length,
			TextLeftPadding: p.TextLeftPadding, MarginTop: p.MarginTop,
		}, n)
		outside := 0
		for _, x := range lefts {
			if x < 0 || x >= p.Width {
				outside++
			}
		}
		return map[string]any{"width": p.Width, "text_length": n, "lefts": lefts, "outside": outside}
	case "issue":
		via, profile, as := r.str(s["via"], "via"), r.str(s["profile"], "profile"), r.str(s["as"], "as")
		if via == "api" {
			r.last = r.client.Get("/captcha/api/" + profile)
			var body struct {
				Key string `json:"key"`
			}
			if r.last.Status == http.StatusOK {
				if err := json.Unmarshal([]byte(r.last.Body), &body); err != nil {
					t.Fatal(err)
				}
				r.keys[as] = body.Key
				r.answers[as] = r.rec.AnswerFor(t, body.Key)
			}
		} else {
			r.last = r.client.Get("/captcha/" + profile)
			if r.last.Status == http.StatusOK {
				r.answers[as] = r.rec.Answer(t, profile)
			}
		}

		return map[string]int{"status": r.last.Status}
	case "check":
		value, _ := r.value(s["value"])
		res := r.client.WithHeader(profileHeader, r.checkProfile(s)).Post("/_case/check", map[string][]string{"value": {value}})
		var ok bool
		if err := json.Unmarshal([]byte(res.Body), &ok); err != nil {
			t.Fatalf("step %d: %d %s", i, res.Status, res.Body)
		}

		return ok
	case "api_check":
		value, _ := r.value(s["value"])
		key, _ := r.value(s["key"])
		ok, err := captcha.CheckKey(r.client.Context(), key, value, r.str(s["profile"], "profile"))
		if err != nil {
			t.Fatal(err)
		}

		return ok
	case "rule":
		body := map[string]any{}
		if v, ok := r.value(s["value"]); ok {
			body["captcha"] = v
		}
		var params []json.RawMessage
		_ = json.Unmarshal(s["params"], &params)
		if len(params) > 0 {
			body["captcha_key"], _ = r.value(params[0])
		}
		if len(params) > 1 {
			body["profile"], _ = r.value(params[1])
		}
		res := r.client.WithHeader(ruleHeader, r.str(s["rule"], "rule")).WithHeader(profileHeader, r.checkProfile(s)).PostJSON("/_case/rule", body)
		switch res.Status {
		case http.StatusOK:
			return true
		case http.StatusUnprocessableEntity:
			return false
		}
		t.Fatalf("step %d: rule answered %d %s", i, res.Status, res.Body)
	case "session_has":
		var has bool
		_ = json.Unmarshal([]byte(r.client.Get("/_case/session_has").Body), &has)

		return has
	case "travel":
		var seconds int
		_ = json.Unmarshal(s["seconds"], &seconds)
		r.client.Travel(time.Duration(seconds) * time.Second)

		return nil
	case "request":
		path := r.str(s["path"], "path")
		switch r.str(s["method"], "method") {
		case http.MethodGet:
			r.last = r.client.Get(path)
		case http.MethodHead:
			r.last = r.client.Head(path)
		default:
			t.Fatalf("method %s", s["method"])
		}

		return map[string]int{"status": r.last.Status}
	case "image_size":
		if r.last == nil || r.last.Status != http.StatusOK {
			return nil
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader([]byte(r.last.Body)))
		if err != nil {
			return nil
		}

		return []any{cfg.Width, cfg.Height, r.last.Header.Get("Content-Type")}
	case "answer_length":
		var v struct {
			From string `json:"from"`
		}
		_ = json.Unmarshal(s["value"], &v)
		answer, ok := r.answers[v.From]
		if !ok {
			return nil
		}

		return len([]rune(answer))
	case "key_shape":
		key, _ := r.value(s["key"])
		if len(key) == 22 && !strings.HasPrefix(key, "$2") {
			return "id"
		}

		return key
	case "offline_verify":
		// The key is an opaque id: nothing to verify a guess against.
		key, _ := r.value(s["key"])

		return strings.HasPrefix(key, "$2")
	case "facade_create":
		profile := r.str(s["profile"], "profile")
		if _, err := captcha.Issue(r.client.Context(), profile); err != nil {
			t.Fatal(err)
		}
		r.facade = profile

		return http.StatusOK
	case "facade_prop":
		p := r.pkg.Config().Profiles[r.facade]
		switch name := r.str(s["name"], "name"); name {
		case "fontColors":
			if p.FontColors == nil {
				return []string{}
			}

			return p.FontColors
		case "lines":
			return p.Lines
		default:
			t.Fatalf("facade property %q isn't mapped", name)
		}
	}
	t.Fatalf("step %d: op %q isn't mapped", i, op)

	return nil
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)

	return string(b)
}

func sameJSON(t *testing.T, got any, want json.RawMessage) bool {
	t.Helper()
	var a, b any
	_ = json.Unmarshal([]byte(mustJSON(got)), &a)
	if err := json.Unmarshal(want, &b); err != nil {
		t.Fatal(err)
	}

	return reflect.DeepEqual(a, b)
}
