package captcha_test

import (
	"net/url"
	"strings"
	"testing"

	captcha "github.com/bowerbird-si/laravel-go-captcha"
)

func TestImgAllowsOnlyImagePresentationAttributes(t *testing.T) {
	client, _ := newApp(t)
	img := captcha.Img(client.Context(), "contact",
		captcha.Attr{Name: "srcset", Value: "blocked"},
		captcha.Attr{Name: "ID", Value: "code"},
		captcha.Attr{Name: "style", Value: "blocked"},
		captcha.Attr{Name: "title", Value: `&"<>'`},
		captcha.Attr{Name: "attributionsrc", Value: "blocked"},
		captcha.Attr{Name: "width", Value: "160"},
		captcha.Attr{Name: "height", Value: "50"},
		captcha.Attr{Name: "x-init", Value: "blocked"},
		captcha.Attr{Name: "loading", Value: "lazy"},
		captcha.Attr{Name: "decoding", Value: "async"},
		captcha.Attr{Name: "onclick", Value: "blocked"},
		captcha.Attr{Name: "role", Value: "img"},
		captcha.Attr{Name: "ARIA-describedby", Value: "hint"},
		captcha.Attr{Name: "aria-label invalid", Value: "blocked"},
		captcha.Attr{Name: "src", Value: "blocked"},
	)
	const want = `" ID="code" title="&amp;&quot;&lt;&gt;&#39;" width="160" height="50" loading="lazy" decoding="async" role="img" ARIA-describedby="hint" alt="captcha">`
	_, suffix, _ := strings.Cut(string(img), "?")
	if len(suffix) < 8 || suffix[8:] != want {
		t.Fatalf("Img = %s, want suffix %s", img, want)
	}
}

func TestSrcInvalidProfileFallsBackToDefault(t *testing.T) {
	client, _ := newApp(t)
	for _, name := range []string{"", ".", "..", "a/b", "a%2fb", "a b", "a?b", "é", "api", strings.Repeat("x", 65), "Valid-012_"} {
		t.Run(name, func(t *testing.T) {
			src, err := url.Parse(captcha.Src(client.Context(), name))
			if err != nil {
				t.Fatal(err)
			}
			want := "/captcha/default"
			if name == "Valid-012_" {
				want = "/captcha/" + name
			}
			if src.EscapedPath() != want || len(src.RawQuery) != 8 {
				t.Errorf("Src(%q) = %s, want %s and an eight-character cache buster", name, src, want)
			}
		})
	}
}

func TestParsePHPConfigIgnoresDriver(t *testing.T) {
	cfg, err := captcha.ParsePHPConfig([]byte(`{"driver":"imagick","default":{"width":210}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Profiles) != 1 || cfg.Profiles["default"].Width != 210 {
		t.Fatalf("unexpected profiles: %+v", cfg.Profiles)
	}
}

func TestParsePHPConfigRejectsNonpositiveExpiry(t *testing.T) {
	for _, expiry := range []string{"0", "-1"} {
		_, err := captcha.ParsePHPConfig([]byte(`{"default":{"expire":` + expiry + `}}`))
		if err == nil || !strings.Contains(err.Error(), "Expire = captcha.NoDeadline") {
			t.Errorf("expire %s: got %v, want the Go NoDeadline hint", expiry, err)
		}
	}
}
