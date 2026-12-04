package draw

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/bowerbird-si/laravel-go-captcha/assets"
	"golang.org/x/image/font/sfnt"
)

// Assets supplies PHP's fontsDirectory and bgsDirectory. Paths name files or
// directories in FS, or on disk if FS is nil. A "{assets}/" prefix selects
// PHP's bundled files. Nil lists select the corresponding bundled directory.
type Assets struct {
	// FS is the filesystem holding PHP's asset paths.
	FS fs.FS
	// Fonts and Backgrounds correspond to PHP's fontsDirectory and bgsDirectory.
	Fonts, Backgrounds []string
}

const (
	maxAssetBytes             = 8 << 20
	maxBackgroundPixels       = 16_000_000
	maxCachedBackgroundPixels = 64_000_000
)

type assetLoader struct {
	sourceFS           fs.FS
	embedded           fs.FS
	fonts              map[string]*sfnt.Font
	backgrounds        map[string]image.Image
	resized            map[backgroundSize]*image.RGBA
	backgroundPixels   int
	defaultFonts       []*sfnt.Font
	defaultBackgrounds []string
}

type backgroundSize struct {
	file string
	size image.Point
}

func newLoader(s Assets) (*assetLoader, error) {
	embedded := assets.FS()
	if embedded == nil && (len(s.Fonts) == 0 || len(s.Backgrounds) == 0) {
		return nil, fmt.Errorf("captcha_noassets requires explicit Fonts and Backgrounds")
	}
	if s.Fonts == nil {
		s.Fonts = []string{"{assets}/fonts"}
	}
	if s.Backgrounds == nil {
		s.Backgrounds = []string{"{assets}/backgrounds"}
	}

	l := &assetLoader{
		sourceFS: s.FS, embedded: embedded,
		fonts: map[string]*sfnt.Font{}, backgrounds: map[string]image.Image{},
		resized: map[backgroundSize]*image.RGBA{},
	}
	var err error
	if l.defaultFonts, err = l.fontSet(s.Fonts); err != nil {
		return nil, fmt.Errorf("fonts: %w", err)
	}
	if l.defaultBackgrounds, err = l.backgroundFiles(s.Backgrounds); err != nil {
		return nil, fmt.Errorf("backgrounds: %w", err)
	}
	for _, name := range l.defaultBackgrounds {
		if _, err := l.loadBackground(name); err != nil {
			return nil, fmt.Errorf("backgrounds: %q: %w", name, err)
		}
	}

	return l, nil
}

func (l *assetLoader) asset(name string) (fs.FS, string, error) {
	if name, ok := strings.CutPrefix(name, "{assets}/"); ok {
		if l.embedded == nil {
			return nil, "", fmt.Errorf("bundled assets are unavailable with captcha_noassets")
		}
		return l.embedded, name, nil
	}
	if l.sourceFS != nil {
		return l.sourceFS, name, nil
	}
	abs, err := filepath.Abs(name)
	if err != nil {
		return nil, "", err
	}
	return os.DirFS(filepath.Dir(abs)), filepath.Base(abs), nil
}

func (l *assetLoader) files(paths []string, extensions ...string) ([]string, error) {
	var files []string
	for _, name := range paths {
		fsys, file, err := l.asset(name)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", name, err)
		}
		info, err := fs.Stat(fsys, file)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", name, err)
		}
		if !info.IsDir() {
			files = append(files, name)
			continue
		}
		entries, err := fs.ReadDir(fsys, file)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", name, err)
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			for _, ext := range extensions {
				if strings.EqualFold(path.Ext(entry.Name()), ext) {
					files = append(files, path.Join(filepath.ToSlash(name), entry.Name()))
					break
				}
			}
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no files found in %q", paths)
	}

	return files, nil
}

func (l *assetLoader) fontSet(paths []string) ([]*sfnt.Font, error) {
	if paths == nil {
		return l.defaultFonts, nil
	}
	files, err := l.files(paths, ".ttf", ".otf")
	if err != nil {
		return nil, err
	}
	fonts := make([]*sfnt.Font, 0, len(files))
	for _, name := range files {
		f, err := l.loadFont(name)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", name, err)
		}
		fonts = append(fonts, f)
	}

	return fonts, nil
}

func (l *assetLoader) loadFont(name string) (*sfnt.Font, error) {
	if f := l.fonts[name]; f != nil {
		return f, nil
	}
	data, err := l.readAsset(name)
	if err != nil {
		return nil, err
	}
	f, err := sfnt.Parse(data)
	if err != nil {
		return nil, err
	}
	l.fonts[name] = f

	return f, nil
}

// readAsset checks the reported size before reading and bounds the read even
// if the filesystem reports a stale or inaccurate size.
func (l *assetLoader) readAsset(name string) ([]byte, error) {
	fsys, file, err := l.asset(name)
	if err != nil {
		return nil, err
	}
	f, err := fsys.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > maxAssetBytes {
		return nil, fmt.Errorf("asset exceeds the 8 MiB file limit")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxAssetBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxAssetBytes {
		return nil, fmt.Errorf("asset exceeds the 8 MiB file limit")
	}
	return data, nil
}

func (l *assetLoader) reserveBackgroundPixels(width, height int) error {
	pixels := width * height
	if pixels > maxCachedBackgroundPixels-l.backgroundPixels {
		return fmt.Errorf("decoded and resized backgrounds exceed the %d pixel budget", maxCachedBackgroundPixels)
	}
	l.backgroundPixels += pixels
	return nil
}

func (l *assetLoader) backgroundFiles(paths []string) ([]string, error) {
	return l.files(paths, ".png", ".jpg", ".jpeg", ".gif")
}

func (l *assetLoader) backgroundSet(paths []string, size image.Point) ([]*image.RGBA, error) {
	files := l.defaultBackgrounds
	if paths != nil {
		var err error
		files, err = l.backgroundFiles(paths)
		if err != nil {
			return nil, err
		}
	}
	backgrounds := make([]*image.RGBA, 0, len(files))
	for _, name := range files {
		key := backgroundSize{file: name, size: size}
		resized := l.resized[key]
		if resized == nil {
			img, err := l.loadBackground(name)
			if err != nil {
				return nil, fmt.Errorf("%q: %w", name, err)
			}
			if err := l.reserveBackgroundPixels(size.X, size.Y); err != nil {
				return nil, fmt.Errorf("%q at %dx%d: %w", name, size.X, size.Y, err)
			}
			resized = resizeBackground(img, size)
			l.resized[key] = resized
		}
		backgrounds = append(backgrounds, resized)
	}

	return backgrounds, nil
}

func (l *assetLoader) loadBackground(name string) (image.Image, error) {
	if img := l.backgrounds[name]; img != nil {
		return img, nil
	}
	data, err := l.readAsset(name)
	if err != nil {
		return nil, err
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if config.Width <= 0 || config.Height <= 0 || config.Width > maxBackgroundPixels/config.Height {
		return nil, fmt.Errorf("background %dx%d exceeds the %d pixel limit", config.Width, config.Height, maxBackgroundPixels)
	}
	if err := l.reserveBackgroundPixels(config.Width, config.Height); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	l.backgrounds[name] = img

	return img, nil
}

// resizeBackground follows GD's imagecopyresampled area averaging. Each output
// pixel receives the source pixels it overlaps, weighted by the overlap area.
// The channels are premultiplied so transparent pixels contribute no colour.
func resizeBackground(src image.Image, size image.Point) *image.RGBA {
	bounds := src.Bounds()
	dst := image.NewRGBA(image.Rectangle{Max: size})
	sw, sh := int64(bounds.Dx()), int64(bounds.Dy())
	dw, dh := int64(size.X), int64(size.Y)

	// Measure each axis in units of 1/destination length of a source pixel
	// so the overlaps are exact integers. Each destination pixel has area
	// sw*sh in these units. RGBA returns 16-bit channels, so divide by 257
	// as well to round the average to the nearest 8-bit value.
	scale := sw * sh * 257
	for y := range dh {
		top, bottom := y*sh, (y+1)*sh
		for x := range dw {
			left, right := x*sw, (x+1)*sw
			var r, g, b, a int64
			for sy := top / dh; sy*dh < bottom; sy++ {
				height := min(bottom, (sy+1)*dh) - max(top, sy*dh)
				for sx := left / dw; sx*dw < right; sx++ {
					width := min(right, (sx+1)*dw) - max(left, sx*dw)
					area := width * height
					sr, sg, sb, sa := src.At(bounds.Min.X+int(sx), bounds.Min.Y+int(sy)).RGBA()
					r += area * int64(sr)
					g += area * int64(sg)
					b += area * int64(sb)
					a += area * int64(sa)
				}
			}
			dst.SetRGBA(int(x), int(y), color.RGBA{
				R: uint8((r + scale/2) / scale),
				G: uint8((g + scale/2) / scale),
				B: uint8((b + scale/2) / scale),
				A: uint8((a + scale/2) / scale),
			})
		}
	}
	return dst
}
