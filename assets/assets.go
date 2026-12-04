//go:build !captcha_noassets

// Package assets contains the fonts and backgrounds shipped by mews/captcha.
package assets

import (
	"embed"
	"io/fs"
)

// FS returns the assets served from PHP's fontsDirectory and bgsDirectory.
func FS() fs.FS { return bundled }

//go:embed fonts backgrounds
var bundled embed.FS
