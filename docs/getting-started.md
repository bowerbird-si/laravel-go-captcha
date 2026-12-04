# Getting started

## Install

```sh
go get github.com/bowerbird-si/laravel-go-captcha
```

Add the package to your application:

```go
// bootstrap/app.go
Packages: []laravel.Package{
	captcha.New(),
},
```

That registers two routes:

- `GET /captcha/{profile}`: a session captcha image, for server-rendered forms. It runs in the `web`
  middleware group, because the challenge is tied to the session.
- `GET /captcha/api/{profile}`: a keyed captcha for APIs and single-page apps. It returns JSON
  `{"sensitive", "key", "img"}` and doesn't use the session.

The profile is optional and defaults to `default`. The five profiles mews/captcha ships are there:
`default`, `flat`, `mini`, `inverse` and `math`.

The challenges live in your application's cache, which must be shared between processes. In
production, use Redis or the database cache (see [Configuration](configuration.md#the-challenge-store)).

## A session form

Show the image and an input in your template:

```html
<img src="{{captchaSrc "default"}}" alt="Security code">
<input name="captcha" autocomplete="off">
```

Check the answer with the `captcha.Rule` validation rule. It needs the request, so build it in the form's
`Rules(r *web.Request)` method:

```go
type ContactForm struct {
	Message string `json:"message"`
	Captcha string `json:"captcha"`
}

func (f *ContactForm) Rules(r *web.Request) (validation.Rules, error) {
	return validation.For(f,
		rule.Field(&f.Message, rule.Required),
		rule.Field(&f.Captcha, rule.Required, captcha.Rule(r)),
	), nil
}
```

A correct answer passes once. Reusing it, a wrong answer, an expired challenge or a challenge for another
profile all fail with "The captcha is incorrect." The rule fails a missing or empty answer even without
`rule.Required`.

For another profile, name it in both places: `{{captchaSrc "math"}}` and `captcha.Rule(r).Profile("math")`.

## A keyed form for an API

The client fetches `GET /captcha/api/default`, shows `img` (a data URI), and sends the answer back with
`key`:

```go
type KeyedForm struct {
	Captcha    string `json:"captcha"`
	CaptchaKey string `json:"captcha_key"`
}

func (f *KeyedForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Captcha, rule.Required, captcha.Keyed()))
}
```

`captcha.Keyed()` reads the challenge id from the `captcha_key` field. The key is an opaque random id:
nothing the client receives can check a guess.

## A keyed form rendered by the server

Issue the challenge in the handler and mark the page as not cacheable, so a cached page can't hand one
challenge to many visitors:

```go
func contact(r *web.Request) *web.Response {
	ch, err := captcha.Issue(r, "default")
	if err != nil {
		return web.Fail(err)
	}

	return ch.NoStore(web.View("contact", ContactPage{Captcha: ch}))
}
```

```html
<form method="POST">{{csrfField}}{{captchaField .Captcha}}<input name="captcha"></form>
```

## Checking in code

```go
ok, err := captcha.Check(r, value)                    // the session challenge, profile "default"
ok, err := captcha.Check(r, value, captcha.WithProfile("math"))
ok, err := captcha.CheckKey(r, key, value, "default") // a keyed challenge
```

An error means the check couldn't run, for example because the store didn't answer. Treat it as a failed
captcha.
