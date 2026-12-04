package captcha

import (
	"context"
	"crypto/sha256"
	"fmt"
	"html/template"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/rate"
	"go.laravel.com/str"
	"go.laravel.com/urls"
	"go.laravel.com/web"
)

// Src is PHP's captcha_src. It returns an absolute URL for a session image
// with an eight-character cache buster. An empty or invalid profile name
// uses "/captcha/default".
func Src(ctx context.Context, profile string) string {
	if !validProfileName(profile) {
		profile = "default"
	}
	return urls.To(ctx, "/captcha/"+profile) + "?" + str.Random(8)
}

// Attr is a name and value from PHP's captcha_img attributes array.
type Attr struct {
	Name, Value string
}

// Img is PHP's captcha_img. It renders a session image with escaped
// attributes in caller order. It accepts alt, class, id, title, width,
// height, loading, decoding, role and aria-* attributes. If the caller
// omits alt, it supplies alt="captcha".
func Img(ctx context.Context, profile string, attrs ...Attr) template.HTML {
	var out strings.Builder
	writeImage(&out, Src(ctx, profile), attrs)

	return template.HTML(out.String())
}

// Image is PHP's captcha() helper. It issues a session challenge and returns
// its JPEG response. Use it in a web handler with session middleware.
func Image(r *web.Request, profile string) *web.Response {
	return From(r).image(r, profile)
}

var attrName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*$`)

var escapeAttr = strings.NewReplacer("&", "&amp;", "\"", "&quot;", "<", "&lt;", ">", "&gt;", "'", "&#39;")

func writeAttr(out *strings.Builder, name, value string) {
	out.WriteByte(' ')
	out.WriteString(name)
	out.WriteString(`="`)
	out.WriteString(escapeAttr.Replace(value))
	out.WriteByte('"')
}

func writeImage(out *strings.Builder, src string, attrs []Attr) {
	out.WriteString("<img")
	writeAttr(out, "src", src)
	hasAlt := false
	for _, attr := range attrs {
		if !attrName.MatchString(attr.Name) {
			continue
		}
		name := strings.ToLower(attr.Name)
		switch name {
		case "alt", "class", "id", "title", "width", "height", "loading", "decoding", "role":
		default:
			if len(name) == len("aria-") || !strings.HasPrefix(name, "aria-") {
				continue
			}
		}
		writeAttr(out, attr.Name, attr.Value)
		hasAlt = hasAlt || name == "alt"
	}
	if !hasAlt {
		writeAttr(out, "alt", "captcha")
	}
	out.WriteByte('>')
}

// recordIssuance reserves one attempt in the client's rolling minute. The
// framework's token bucket refills continuously, so it cannot enforce this
// window. A compare-and-swap reserves each attempt across app processes.
func recordIssuance(ctx context.Context, ch *cache.Cache, limit int) error {
	sum := sha256.Sum256([]byte(client(ctx)))
	key := fmt.Sprintf("captcha:issue:%x", sum[:16])
	ctx, cancel := cacheContext(ctx)
	defer cancel()
	for range 100 {
		old, found, err := ch.Get[[]int64](ctx, key)
		if err != nil {
			return err
		}
		now := date.Now(ctx)
		cutoff := now.Add(-time.Minute).UnixNano()
		start := sort.Search(len(old), func(i int) bool { return old[i] > cutoff })
		recent := old[start:]
		if len(recent) >= limit {
			expires := time.Unix(0, recent[len(recent)-limit]).Add(time.Minute)
			return &rate.TooManyAttemptsError{Limit: limit, RetryAfter: expires.Sub(now)}
		}

		next := append(slices.Clone(recent), now.UnixNano())
		slices.Sort(next) // request clocks may differ between processes
		var previous any
		if found {
			previous = old
		}
		// Expire the cache entry after the latest attempt ages out. Give
		// stores with coarse TTL precision time to keep the full window.
		ttl := time.Unix(0, next[len(next)-1]).Add(time.Minute + time.Second).Sub(now)
		swapped, err := ch.CompareAndSwap(ctx, key, previous, next, ttl)
		if err != nil || swapped {
			return err
		}
	}
	return fmt.Errorf("captcha: the issuance count kept changing")
}
