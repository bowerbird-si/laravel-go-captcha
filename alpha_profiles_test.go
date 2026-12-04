package captcha_test

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"

	captcha "github.com/bowerbird-si/laravel-go-captcha"
	"github.com/bowerbird-si/laravel-go-captcha/captchatest"
)

func TestUnusableProfilesFailAtStartup(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		change     func(*captcha.Config, *captcha.Profile)
	}{
		{"empty entry", "empty, whitespace-only or invalid", func(c *captcha.Config, _ *captcha.Profile) {
			c.Characters = []string{""}
		}},
		{"whitespace entry", "whitespace-only", func(_ *captcha.Config, p *captcha.Profile) {
			p.Characters = []string{" \u2003\t"}
		}},
		{"overlong entry", "entry is 257 bytes", func(_ *captcha.Config, p *captcha.Profile) {
			p.Characters = []string{strings.Repeat("x", 257)}
		}},
		{"overlong answer", "longest normalized entry is 258 bytes", func(c *captcha.Config, _ *captcha.Profile) {
			c.Characters = []string{"x", strings.Repeat("x", 43)}
		}},
		{"lowercase expansion", "longest normalized entry is 258 bytes", func(_ *captcha.Config, p *captcha.Profile) {
			p.Characters = []string{strings.Repeat("İ", 86)}
			p.Length = 1
		}},
		{"missing glyph within an entry", "no font can draw every character", func(_ *captcha.Config, p *captcha.Profile) {
			p.Characters = []string{"a", "b\U0010FFFF"}
		}},
		{"one-pixel width", "at least 8 pixels per drawn entry", func(_ *captcha.Config, p *captcha.Profile) {
			p.Width = 1
		}},
		{"padding leaves seven pixels per entry", "TextLeftPadding", func(_ *captcha.Config, p *captcha.Profile) {
			p.TextLeftPadding = p.Width - 7*p.Length
		}},
		{"math spacing uses all nine slots", "/ 9", func(_ *captcha.Config, p *captcha.Profile) {
			p.Math, p.Width = true, 70
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pkg := newTestCaptcha(func(c *captcha.Config) {
				p := c.Profiles["default"]
				tc.change(c, &p)
				c.Profiles["default"] = p
			})
			_, err := laravel.New(laravel.Options{
				Packages: []laravel.Package{pkg},
				Env: config.NewEnv(map[string]string{
					"APP_KEY": testKey, "CACHE_STORE": "memory", "CAPTCHA_SINGLE_PROCESS": "true",
				}),
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("startup error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestIssuedAnswerUsesFullLowercase(t *testing.T) {
	pkg := newTestCaptcha(func(c *captcha.Config) {
		p := captcha.Defaults()
		p.Characters = []string{"İ"}
		p.Fonts = []string{"assets/fonts/ABeeZee_regular.ttf"}
		c.Profiles["default"] = p
	})
	rec := captchatest.Record(pkg)
	ctx := alphaProfileClient(t, pkg).Context()
	ch, err := captcha.Issue(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := rec.AnswerFor(t, ch.Key), strings.Repeat("i\u0307", 5); got != want {
		t.Fatalf("issued answer = %q, want %q", got, want)
	}
	if ok, err := captcha.CheckKey(ctx, ch.Key, strings.Repeat("İ", 5), "default"); !ok || err != nil {
		t.Fatalf("checking the uppercase equivalent returned %t, %v", ok, err)
	}
}

type profileRenderFunc func(captcha.Profile, []string) ([]byte, error)

func (f profileRenderFunc) Render(p captcha.Profile, text []string) ([]byte, error) {
	return f(p, text)
}

func TestProfileReplacementReachesIssuance(t *testing.T) {
	want := captcha.Profile{
		Length: 4, Width: 192, Height: 48, Quality: 72,
		Math: true, Expire: captcha.NoDeadline, Attempts: captcha.Unlimited, Sensitive: true,
		Characters: []string{"K"},
		Lines:      0, LineWidth: 3, LineColor: "#4b516c", Angle: 0,
		Contrast: 7, Sharpen: 8, Blur: 1, Invert: true,
		BgImage: false, BgColor: "#e5f6ea", FontColors: []string{"#932112"},
		Fonts: []string{"assets/fonts/Roboto_regular.ttf"}, Backgrounds: []string{"assets/backgrounds/01.png"},
		TextLeftPadding: 0, MarginTop: 6,
	}
	pkg := newTestCaptcha(func(c *captcha.Config) { c.Profiles["default"] = want })
	var drawn string
	pkg.UseRenderer(profileRenderFunc(func(got captcha.Profile, entries []string) ([]byte, error) {
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("renderer received profile %+v, want %+v", got, want)
		}
		drawn = strings.Join(entries, "")
		return []byte("rendered"), nil
	}))
	rec := captchatest.Record(pkg)
	client := alphaProfileClient(t, pkg)
	client.Freeze()
	ctx := client.Context()
	ch, err := captcha.Issue(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(drawn, " = ") || !strings.Contains(drawn, " + ") {
		t.Fatalf("issued text = %q, want a math expression", drawn)
	}
	if ok, err := captcha.CheckKey(ctx, ch.Key, "wrong", "default"); ok || err != nil {
		t.Fatalf("wrong answer returned %t, %v", ok, err)
	}
	client.Travel(2 * time.Minute)
	if ok, err := captcha.CheckKey(client.Context(), ch.Key, rec.AnswerFor(t, ch.Key), "default"); !ok || err != nil {
		t.Fatalf("retry after shipped expiry returned %t, %v", ok, err)
	}
}

func TestProfileCharactersDriveIssuance(t *testing.T) {
	pkg := newTestCaptcha(func(c *captcha.Config) {
		c.Characters = []string{"Z"}
		p := c.Profiles["default"]
		p.Characters, p.Sensitive = []string{"Q7"}, true
		c.Profiles["custom"] = p
	})
	rec := captchatest.Record(pkg)
	ctx := alphaProfileClient(t, pkg).Context()
	ch, err := captcha.Issue(ctx, "custom")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := rec.AnswerFor(t, ch.Key), strings.Repeat("Q7", 6); got != want {
		t.Fatalf("profile answer = %q, want %q", got, want)
	}
}

func TestProfileMarginTopMovesRenderedGlyphs(t *testing.T) {
	img := issueProfileImage(t, func(p *captcha.Profile) { p.MarginTop = 4 })
	if got := profileInkBounds(img).Min.Y; got < 2 || got > 7 {
		t.Fatalf("first ink at y=%d, want y near 4 (automatic margin is 16)", got)
	}
}

func TestProfileTextLeftPaddingMovesRenderedGlyphs(t *testing.T) {
	img := issueProfileImage(t, func(p *captcha.Profile) { p.TextLeftPadding = 32 })
	if got := profileInkBounds(img).Min.X; got < 32 || got > 38 {
		t.Fatalf("first ink at x=%d, want x near 32 (default padding is 4)", got)
	}
}

func TestProfileFontsChangeRenderedGlyphs(t *testing.T) {
	img := issueProfileImage(t, func(p *captcha.Profile) { p.Fonts = []string{"mono.ttf"} })
	ink := profileInkBounds(img)
	// Go Mono's I has horizontal bars spanning over half its ink height.
	// Go Regular's I is a narrow stem.
	if ink.Empty() || ink.Dx()*2 <= ink.Dy() {
		t.Fatalf("first I has ink bounds %v, want the wide bars of Go Mono", ink)
	}
}

func TestProfileBackgroundsChangeRenderedPixels(t *testing.T) {
	img := issueProfileImage(t, func(p *captcha.Profile) { p.Backgrounds = []string{"teal.png"} })
	r, g, b, _ := img.At(0, 0).RGBA()
	if r>>8 > 25 || g>>8 < 140 || b>>8 < 105 {
		t.Fatalf("corner RGB = %d, %d, %d, want teal from the profile's image", r>>8, g>>8, b>>8)
	}
}

func alphaProfileClient(t *testing.T, pkg *captcha.Captcha) *laraveltest.Client {
	t.Helper()
	return laraveltest.New(t, laravel.Options{Packages: []laravel.Package{pkg}}, laraveltest.Env(map[string]string{
		"APP_KEY": testKey, "CACHE_STORE": "memory", "CAPTCHA_SINGLE_PROCESS": "true",
	}))
}

func issueProfileImage(t *testing.T, change func(*captcha.Profile)) image.Image {
	t.Helper()
	pkg := newTestCaptcha(func(c *captcha.Config) {
		c.AssetFS = fstest.MapFS{
			"regular.ttf": {Data: goregular.TTF},
			"mono.ttf":    {Data: gomono.TTF},
			"white.png":   {Data: solidBackgroundPNG(t, color.White)},
			"teal.png":    {Data: solidBackgroundPNG(t, color.NRGBA{R: 10, G: 160, B: 123, A: 255})},
		}
		c.Fonts, c.Backgrounds = []string{"regular.ttf"}, []string{"white.png"}
		p := captcha.Defaults()
		p.Width, p.Height, p.Length, p.Quality = 168, 48, 3, 100
		p.Characters, p.Sensitive = []string{"I"}, true
		p.Angle, p.LineColor, p.FontColors = 0, "transparent", []string{"black"}
		change(&p)
		c.Profiles["custom"] = p
	})
	ch, err := captcha.Issue(alphaProfileClient(t, pkg).Context(), "custom")
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(ch.Image))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func solidBackgroundPNG(t *testing.T, fill color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	draw.Draw(img, img.Bounds(), image.NewUniform(fill), image.Point{}, draw.Src)
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func profileInkBounds(img image.Image) image.Rectangle {
	var ink image.Rectangle
	// Look only at the first glyph, which stays in the first third of the image.
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() / 3 {
			r, _, _, _ := img.At(x, y).RGBA()
			if r < 128*257 {
				ink = ink.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return ink
}
