package captcha

import (
	"errors"
	"net/http"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func (c *Captcha) routes(app *laravel.Registrar) {
	// The image route needs the session: it is PHP's session mode.
	app.Web(func(route *routing.Router, _ *config.Config) {
		route.Get("/captcha/{profile?}", c.imageRoute).Name("captcha.image")
	})
	// The keyed route runs without the web group, so it never loads or
	// writes a session.
	app.Bare(func(route *routing.Router, _ *config.Config) {
		route.Get("/captcha/api/{profile?}", c.apiRoute).Name("captcha.api")
	})
}

func imageHeaders(res *web.Response) *web.Response {
	res.Header.Set("Content-Type", "image/jpeg")
	res.Header.Set("Content-Disposition", `inline; filename="image.jpg"`)
	res.Header.Set("Cache-Control", "no-store")

	return res
}

// imageRoute answers GET /captcha/{profile?} with a JPEG, like PHP.
func (c *Captcha) imageRoute(r *web.Request) *web.Response {
	return c.image(r, r.PathValue("profile"))
}

func (c *Captcha) image(r *web.Request, profile string) *web.Response {
	if c.cfg.Disable {
		return web.Abort(http.StatusNotFound)
	}
	name, p, ok := c.profile(profile)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if r.Method == http.MethodHead {
		return imageHeaders(&web.Response{Status: http.StatusOK, Header: http.Header{}})
	}
	if !r.HasSession() {
		return web.Fail(errors.New("captcha: the image request has no session: use the web middleware group"))
	}
	img, err := c.issueSession(r, name, p)
	if err != nil {
		return issueFailure(err)
	}

	return imageHeaders(&web.Response{Status: http.StatusOK, Header: http.Header{}, Body: img})
}

// apiRoute answers GET /captcha/api/{profile?} with {sensitive, key, img}, as
// PHP's API route does, except that key is an opaque id.
func (c *Captcha) apiRoute(r *web.Request) *web.Response {
	name, _, ok := c.profile(r.PathValue("profile"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if r.Method == http.MethodHead {
		res := &web.Response{Status: http.StatusOK, Header: http.Header{}}
		res.Header.Set("Content-Type", "application/json")
		res.Header.Set("Cache-Control", "no-store")

		return res
	}
	ch, err := c.Issue(r, name)
	if err != nil {
		return issueFailure(err)
	}
	res := web.JSON(map[string]any{"sensitive": ch.Sensitive, "key": ch.Key, "img": ch.DataURI()})

	return ch.NoStore(res)
}

func issueFailure(err error) *web.Response {
	if errors.Is(err, ErrRendererBusy) {
		res := web.Abort(http.StatusServiceUnavailable)
		res.Header.Set("Cache-Control", "no-store")
		res.Header.Set("Retry-After", "1")
		return res
	}
	return web.Fail(err)
}
