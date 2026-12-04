package draw

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/bowerbird-si/laravel-go-captcha/assets"
	xdraw "golang.org/x/image/draw"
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

const maxBackgroundPixels = 16_000_000

type assetLoader struct {
	sourceFS           fs.FS
	embedded           fs.FS
	fonts              map[string]*sfnt.Font
	backgrounds        map[string]image.Image
	resized            map[backgroundSize]*image.RGBA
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
		return nil, fmt.Errorf("Fonts: %w", err)
	}
	if l.defaultBackgrounds, err = l.backgroundFiles(s.Backgrounds); err != nil {
		return nil, fmt.Errorf("Backgrounds: %w", err)
	}
	for _, name := range l.defaultBackgrounds {
		if _, err := l.loadBackground(name); err != nil {
			return nil, fmt.Errorf("Backgrounds: %q: %w", name, err)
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
	fsys, file, err := l.asset(name)
	if err != nil {
		return nil, err
	}
	data, err := fs.ReadFile(fsys, file)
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
			resized = image.NewRGBA(image.Rectangle{Max: size})
			xdraw.BiLinear.Scale(resized, resized.Bounds(), img, img.Bounds(), xdraw.Src, nil)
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
	fsys, file, err := l.asset(name)
	if err != nil {
		return nil, err
	}
	data, err := fs.ReadFile(fsys, file)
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
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	l.backgrounds[name] = img

	return img, nil
}
