package captcha

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"image/jpeg"
	"time"

	"github.com/bowerbird-si/laravel-go-captcha/draw"
)

// Renderer draws a challenge's characters and returns a JPEG, as PHP's
// ImageManager does. Render is called concurrently within the configured
// render slots. The context carries the request's deadline.
type Renderer interface {
	Render(ctx context.Context, profile string, p Profile, text []string) ([]byte, error)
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
	if c.cfg.Renderer != nil {
		img, err := c.cfg.Renderer.Render(ctx, name, snapshotProfile(p), text)
		if err != nil {
			return nil, err
		}
		meta, err := jpeg.DecodeConfig(bytes.NewReader(img))
		if err != nil {
			return nil, fmt.Errorf("captcha: renderer returned an invalid JPEG header: %w", err)
		}
		if meta.Width != p.Width || meta.Height != p.Height {
			return nil, fmt.Errorf("captcha: renderer returned a %dx%d JPEG, want %dx%d", meta.Width, meta.Height, p.Width, p.Height)
		}
		return img, ctx.Err()
	}

	var seed [32]byte
	rand.Read(seed[:])
	return c.drawing.Render(name, text, seed)
}
