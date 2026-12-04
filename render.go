package captcha

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/bowerbird-si/laravel-go-captcha/draw"
)

// Renderer draws a challenge's characters as a JPEG. Applications may swap
// it, as PHP applications could bind their own ImageManager.
type Renderer interface {
	Render(p Profile, text []string) ([]byte, error)
}

// ErrRendererBusy means PHP's Captcha::create equivalent could not start an
// image within the render queue's short wait.
var ErrRendererBusy = errors.New("captcha: image renderer is busy")

const renderWait = 50 * time.Millisecond

func (p Profile) drawing() draw.Profile {
	return draw.Profile{
		Width: p.Width, Height: p.Height, Length: p.Length, Quality: p.Quality,
		TextLeftPadding: p.TextLeftPadding, MarginTop: p.MarginTop,
		Angle: p.Angle, Lines: p.Lines, LineWidth: p.LineWidth,
		Contrast: p.Contrast, Sharpen: p.Sharpen, Blur: p.Blur,
		Invert: p.Invert, BgImage: p.BgImage, BgColor: p.BgColor, LineColor: p.LineColor,
		FontColors: p.FontColors, Fonts: p.Fonts, Backgrounds: p.Backgrounds,
	}
}

func prepareRenderer(cfg Config) (draw.Renderer, error) {
	profiles := make(map[string]draw.Profile, len(cfg.Profiles))
	for name, p := range cfg.Profiles {
		profiles[name] = cfg.drawingProfile(p)
	}

	return draw.New(profiles, draw.Assets{FS: cfg.AssetFS, Fonts: cfg.Fonts, Backgrounds: cfg.Backgrounds})
}

func (c *Captcha) render(ctx context.Context, name string, p Profile, text []string) ([]byte, error) {
	timer := time.NewTimer(renderWait)
	defer timer.Stop()
	slots := c.renderSlots
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-timer.C:
		return nil, ErrRendererBusy
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.renderer != nil {
		return c.renderer.Render(p, text)
	}

	var seed [32]byte
	rand.Read(seed[:])
	return c.drawing.Render(name, text, seed)
}
