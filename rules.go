package captcha

import (
	"cmp"
	"context"
	"errors"

	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/bowerbird-si/laravel-go-captcha/internal/challenge"
)

// DefaultMessage is the rule's message. PHP's was the raw key
// "validation.captcha".
const DefaultMessage = "The :attribute is incorrect."

// SessionRule checks the session challenge, PHP's `captcha` rule. Build it in
// the form's Rules(r *web.Request) method, because a rule's context can't
// reach the session.
type SessionRule struct {
	r       *web.Request
	profile string
}

// Rule returns the session rule for r. It requires the "default" profile
// unless Profile names another.
func Rule(r *web.Request) SessionRule {
	return SessionRule{r: r}
}

// Profile requires a challenge of the named profile.
func (s SessionRule) Profile(name string) SessionRule {
	s.profile = name

	return s
}

// Implicit makes the rule run for a missing or blank value, which fails. PHP's
// rule passed a missing captcha when `required` was left out.
func (SessionRule) Implicit() bool { return true }

// Validate checks the answer.
func (s SessionRule) Validate(ctx context.Context, field validation.Field) error {
	c := From(ctx)
	if c.cfg.Disable {
		return nil
	}
	if s.r == nil {
		return errors.New("captcha: captcha.Rule needs the request: build it in Rules(r *web.Request)")
	}
	value := field.String()
	if value == "" {
		return field.Fail(DefaultMessage)
	}
	v, err := c.CheckSession(s.r, value, WithProfile(cmp.Or(s.profile, "default")))

	return verdictError(field, v, err)
}

// KeyedRule checks a keyed challenge, PHP's `captcha_api` rule. It reads the
// challenge id from the key field (captcha_key unless Config.KeyField says
// otherwise), or from KeyedWith.
type KeyedRule struct {
	key     *string
	profile string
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

// Implicit makes the rule run for a missing or blank value, which fails.
func (KeyedRule) Implicit() bool { return true }

// Validate checks the answer.
func (k KeyedRule) Validate(ctx context.Context, field validation.Field) error {
	c := From(ctx)
	if c.cfg.Disable {
		return nil
	}
	value := field.String()
	if value == "" {
		return field.Fail(DefaultMessage)
	}
	key := ""
	if k.key != nil {
		key = *k.key
	} else {
		key = field.Other(c.cfg.KeyField).String()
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
	case v.Kind == challenge.Passed:
		return nil
	default:
		return field.Fail(DefaultMessage)
	}
}
