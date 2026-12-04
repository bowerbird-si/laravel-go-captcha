package captcha_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"

	captcha "github.com/bowerbird-si/laravel-go-captcha"
	"github.com/bowerbird-si/laravel-go-captcha/assets"
)

func newTestCaptcha(changes ...func(*captcha.Config)) *captcha.Captcha {
	return captcha.New(append([]func(*captcha.Config){func(cfg *captcha.Config) {
		if assets.FS() == nil {
			cfg.Fonts = []string{"assets/fonts"}
			cfg.Backgrounds = []string{"assets/backgrounds"}
		}
	}}, changes...)...)
}

func TestAssetStartupErrors(t *testing.T) {
	type scenario struct {
		name, want string
		change     func(*captcha.Config)
	}
	tests := []scenario{
		{"background colour", "oops-bg", func(c *captcha.Config) {
			p := c.Profiles["default"]
			p.BgColor = "oops-bg"
			c.Profiles["default"] = p
		}},
		{"line colour", "oops-line", func(c *captcha.Config) {
			p := c.Profiles["default"]
			p.LineColor = "oops-line"
			c.Profiles["default"] = p
		}},
		{"font colour", "oops-font", func(c *captcha.Config) {
			p := c.Profiles["default"]
			p.FontColors = []string{"red", "oops-font"}
			c.Profiles["default"] = p
		}},
		{"bad font", "invalid-font.ttf", func(c *captcha.Config) {
			p := c.Profiles["default"]
			p.Fonts = []string{"invalid-font.ttf"}
			c.Profiles["default"] = p
		}},
	}
	if assets.FS() == nil {
		tests = append(tests, scenario{"missing assets", "captcha_noassets requires explicit Fonts and Backgrounds", func(c *captcha.Config) {
			c.Fonts, c.Backgrounds = nil, nil
		}})
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := laravel.New(laravel.Options{
				Packages: []laravel.Package{newTestCaptcha(test.change)},
				Env: config.NewEnv(map[string]string{
					"APP_KEY": testKey, "CACHE_STORE": "memory", "CAPTCHA_SINGLE_PROCESS": "true",
				}),
			})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("got %v, want an error that contains %q", err, test.want)
			}
		})
	}
}

type blockingRenderer struct {
	started chan struct{}
	release chan struct{}
}

func (b blockingRenderer) Render(context.Context, string, captcha.Profile, []string) ([]byte, error) {
	close(b.started)
	<-b.release
	return []byte{0xff, 0xd8, 0xff, 0xd9}, nil
}

func TestImageRoutesReturn503WhenRenderingIsSaturated(t *testing.T) {
	block := blockingRenderer{started: make(chan struct{}), release: make(chan struct{})}
	pkg := newTestCaptcha(func(c *captcha.Config) {
		c.RenderConcurrency = 1
		c.Renderer = block
	})
	opts := laravel.Options{Packages: []laravel.Package{pkg}}
	client := laraveltest.New(t, opts, laraveltest.Env(map[string]string{
		"APP_KEY": testKey, "CACHE_STORE": "memory", "CAPTCHA_SINGLE_PROCESS": "true",
	}))
	request := func() int { return client.Get("/captcha/api/default").Status }
	finished := make(chan int, 1)
	go func() { finished <- request() }()
	defer func() {
		close(block.release)
		select {
		case got := <-finished:
			if got != http.StatusOK {
				t.Errorf("first request returned %d; want 200", got)
			}
		case <-time.After(5 * time.Second):
			t.Error("first request did not finish")
		}
	}()
	select {
	case <-block.started:
	case <-time.After(5 * time.Second):
		t.Fatal("first request did not enter the renderer")
	}
	// Use a second requester against the same application.
	for _, path := range []string{"/captcha/default", "/captcha/api/default"} {
		client.WithIP("192.0.2.2").Get(path).AssertStatus(http.StatusServiceUnavailable)
	}
}
