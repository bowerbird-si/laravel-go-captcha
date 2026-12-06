package captcha

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/bowerbird-si/laravel-go-captcha/internal/challenge"
)

// DefaultMessage is the rule's message. PHP's was the raw key
// "validation.captcha".
const DefaultMessage = "The :attribute is incorrect."

// SessionRule checks the session challenge, PHP's `captcha` rule. Use [Session]
// in the web middleware group or [Rule] to supply the request explicitly.
type SessionRule struct {
	r                      *web.Request
	profile                string
	failClosedWhenDisabled bool
}

// Session returns PHP's `captcha` rule for parameterless form Rules methods.
// It finds the session request in the web middleware group and requires the
// "default" profile unless Profile names another.
func Session() SessionRule { return SessionRule{} }

// Rule returns PHP's `captcha` rule for the supplied request. It requires the
// "default" profile unless Profile names another.
func Rule(r *web.Request) SessionRule {
	return SessionRule{r: r}
}

// Profile requires a challenge of the named profile.
func (s SessionRule) Profile(name string) SessionRule {
	s.profile = name

	return s
}

// FailClosedWhenDisabled returns a copy that rejects submissions when captcha
// is disabled, instead of passing them as PHP's `captcha` rule does.
func (s SessionRule) FailClosedWhenDisabled() SessionRule {
	s.failClosedWhenDisabled = true
	return s
}

// Implicit makes the rule run for a missing or blank value, which fails when
// captcha is enabled. PHP's rule passed a missing captcha without `required`.
func (SessionRule) Implicit() bool { return true }

// Validate checks the answer.
func (s SessionRule) Validate(ctx context.Context, field validation.Field) error {
	c := From(ctx)
	input := requestCaptchaInput(ctx)
	input.redact(field.Path)
	if c.cfg.Disable {
		if s.failClosedWhenDisabled {
			slog.WarnContext(ctx, "captcha: rejecting submission because session captcha is disabled")
			return field.Fail(DefaultMessage)
		}
		return nil
	}
	req := s.r
	if req == nil {
		req = requestFrom(ctx)
	}
	if req == nil {
		return errors.New("captcha: captcha.Session needs the web middleware group (StartSession), or pass the request with captcha.Rule(r)")
	}
	value := input.answer(field)
	if value == "" {
		return field.Fail(DefaultMessage)
	}
	v, err := c.CheckSession(req.WithContext(ctx), value, WithProfile(cmp.Or(s.profile, "default")))

	return verdictError(field, v, err)
}

// KeyedRule checks a keyed challenge, PHP's `captcha_api` rule. It reads the
// challenge id from the key field (captcha_key unless Config.KeyField says
// otherwise), or from KeyedWith.
type KeyedRule struct {
	key                    *string
	profile                string
	failClosedWhenDisabled bool
}

// Keyed returns the keyed rule. It requires the "default" profile unless
// Profile names another.
func Keyed() KeyedRule { return KeyedRule{} }

// KeyedWith returns the keyed rule for an id the handler already has.
func KeyedWith(key string) KeyedRule { return KeyedRule{key: &key} }

// Profile requires a challenge of the named profile.
func (k KeyedRule) Profile(name string) KeyedRule {
	k.profile = name

	return k
}

// FailClosedWhenDisabled returns a copy that rejects submissions when captcha
// is disabled, instead of passing them as PHP's `captcha_api` rule does.
func (k KeyedRule) FailClosedWhenDisabled() KeyedRule {
	k.failClosedWhenDisabled = true
	return k
}

// Implicit makes the rule run for a missing or blank value, which fails when
// captcha is enabled.
func (KeyedRule) Implicit() bool { return true }

// Validate checks the answer.
func (k KeyedRule) Validate(ctx context.Context, field validation.Field) error {
	c := From(ctx)
	input := requestCaptchaInput(ctx)
	keyField := field.Other(c.cfg.KeyField)
	input.redact(field.Path)
	input.redact(keyField.Path)
	if c.cfg.Disable {
		if k.failClosedWhenDisabled {
			slog.WarnContext(ctx, "captcha: rejecting submission because keyed captcha is disabled")
			return field.Fail(DefaultMessage)
		}
		return nil
	}
	value := input.answer(field)
	if value == "" {
		return field.Fail(DefaultMessage)
	}
	key := keyField.String()
	if k.key != nil {
		key = *k.key
	} else if input.rawInvalidID(keyField.Path) {
		key = ""
	}
	v, err := c.CheckKeyed(ctx, key, value, k.profile)

	return verdictError(field, v, err)
}

func verdictError(field validation.Field, v Verdict, err error) error {
	switch {
	case errors.Is(err, ErrTooManyFailures):
		return field.Fail("Too many wrong answers. Please try again in a minute.")
	case err != nil:
		return err
	case v.Kind == Passed:
		return nil
	default:
		return field.Fail(DefaultMessage)
	}
}

// captchaInput holds only paths and flags, never the submitted values. It
// covers nested and repeated fields whose concrete paths are known at validation.
type captchaInput struct {
	mu      sync.Mutex
	invalid map[string]inputFlags
	secret  map[string]struct{}
}

type inputFlags uint8

const (
	invalidAnswer inputFlags = 1 << iota
	invalidID
)

type captchaInputKey struct{}

func captureCaptchaInput(r *web.Request, next web.Next) *web.Response {
	input := &captchaInput{}
	r.Transform(func(path string, value any) any {
		s, ok := value.(string)
		if !ok {
			return value
		}
		var flags inputFlags
		if _, ok := challenge.Normalize(s, true); !ok {
			flags |= invalidAnswer
		}
		if len(s) != 0 && !challenge.ValidID(s) {
			flags |= invalidID
		}
		if flags != 0 {
			input.mu.Lock()
			defer input.mu.Unlock()
			if input.invalid == nil {
				input.invalid = make(map[string]inputFlags)
			}
			input.invalid[path] |= flags
		}
		return value
	})
	// QueryInto and ValidateInto parse independent inputs, but Transform
	// visits both. Cache the query first and drop its flags so they cannot
	// invalidate a submitted body field at the same path.
	if r.URL.RawQuery != "" {
		_ = r.QueryInto(&struct{}{})
		input.invalid = nil
	}
	return next(r.WithContext(context.WithValue(r.Context(), captchaInputKey{}, input)))
}

func requestCaptchaInput(ctx context.Context) *captchaInput {
	input, _ := ctx.Value(captchaInputKey{}).(*captchaInput)
	return input
}

func (in *captchaInput) answer(field validation.Field) string {
	if in.flags(field.Path)&invalidAnswer != 0 {
		return string(utf8.RuneError) // Count it as a wrong attempt.
	}
	if in != nil && nonStringInput(field.Input(), field.Path) {
		return string(utf8.RuneError)
	}
	return field.String()
}

// A field's dot path can also name a literal key. Check both shapes so a
// string at one spelling cannot hide a non-string value at the other.
func nonStringInput(value any, path string) bool {
	head, rest, nested := strings.Cut(path, ".")
	switch node := value.(type) {
	case map[string]any:
		if submitted := node[path]; submitted != nil {
			if _, ok := submitted.(string); !ok {
				return true
			}
		}
		return nested && nonStringInput(node[head], rest)
	case []any:
		index, err := strconv.Atoi(head)
		if err != nil || index < 0 || index >= len(node) {
			return false
		}
		if nested {
			return nonStringInput(node[index], rest)
		}
		_, isString := node[index].(string)
		return node[index] != nil && !isString
	default:
		return false
	}
}

func (in *captchaInput) rawInvalidID(path string) bool {
	return in.flags(path)&invalidID != 0
}

func (in *captchaInput) flags(path string) inputFlags {
	if in == nil {
		return 0
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.invalid[path]
}

func (in *captchaInput) redact(path string) {
	if in == nil || path == "" {
		return
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.secret == nil {
		in.secret = make(map[string]struct{})
	}
	in.secret[path] = struct{}{}
}

func scrubCaptchaInput(r *web.Request, next web.Next) *web.Response {
	// WithContext shares request state, including the session loaded by
	// StartSession. Validation can reach that session through its own context.
	res := next(r.WithContext(context.WithValue(r.Context(), webRequestKey{}, r)))
	// Next has finished validation redirects and WithInput responses. The
	// outer StartSession middleware has yet to save the resulting flash data.
	if in := requestCaptchaInput(r); in != nil && r.HasSession() {
		in.mu.Lock()
		defer in.mu.Unlock()
		for path := range in.secret {
			r.Session().Forget("_old_input." + path)
		}
	}
	return res
}
