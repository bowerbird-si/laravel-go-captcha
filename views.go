package captcha

import (
	"cmp"
	"context"
	"embed"
	"errors"
	"html/template"
	"net/url"
	"strings"
)

//go:embed refresh.js
var refreshAssets embed.FS

func (c *Captcha) viewFuncs(ctx context.Context) template.FuncMap {
	return template.FuncMap{
		"captchaSrc": func(profile string) string {
			return Src(ctx, profile)
		},
		"captchaImg": func(profile string, pairs ...string) (template.HTML, error) {
			if len(pairs)%2 != 0 {
				return "", errors.New("captchaImg: attributes need alternating names and values")
			}
			var attrs []Attr
			for i := 0; i < len(pairs); i += 2 {
				attrs = append(attrs, Attr{Name: pairs[i], Value: pairs[i+1]})
			}
			return Img(ctx, profile, attrs...), nil
		},
		"captchaField": c.captchaField,
	}
}

// captchaField renders the image and hidden key from an issued challenge,
// like the img and key from PHP's Captcha::create in API mode. Use
// Challenge.NoStore on the page response. To offer refresh, wrap the field
// and a refresh button together and load the optional vendor asset:
//
//	<div data-captcha-field>
//	  {{captchaField .Captcha}}
//	  <button type="button" data-captcha-refresh>New security code</button>
//	</div>
//	<script defer src="{{vendorAsset "captcha" "refresh.js"}}"></script>
func (c *Captcha) captchaField(ch Challenge) template.HTML {
	var out strings.Builder
	profile := url.PathEscape(cmp.Or(ch.Profile, "default"))
	out.WriteString("<img")
	writeAttr(&out, "src", ch.DataURI())
	writeAttr(&out, "data-captcha-url", "/captcha/api/"+profile)
	out.WriteString(` alt="captcha"><input type="hidden"`)
	writeAttr(&out, "name", c.cfg.KeyField)
	writeAttr(&out, "value", ch.Key)
	out.WriteByte('>')

	return template.HTML(out.String())
}
