package captcha

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// Renderer draws a challenge's characters as a JPEG. Applications may swap
// it, as PHP applications could bind their own ImageManager.
type Renderer interface {
	Render(p Profile, text []string) ([]byte, error)
}

// plainRenderer is the stand-in renderer of the challenge core milestone:
// the characters on a white background. The drawing milestone replaces it
// with the full pipeline.
type plainRenderer struct{}

func (plainRenderer) Render(p Profile, text []string) ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, p.Width, p.Height))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	d := font.Drawer{Dst: img, Src: image.NewUniform(color.Black), Face: basicfont.Face7x13}
	for i, c := range text {
		x := p.TextLeftPadding + i*(p.Width-p.TextLeftPadding)/len(text)
		d.Dot = fixed.P(x, p.Height/2+5)
		d.DrawString(c)
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: p.Quality}); err != nil {
		return nil, err
	}

	return out.Bytes(), nil
}
