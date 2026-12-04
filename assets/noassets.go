//go:build captcha_noassets

// Package assets exposes the bundled mews/captcha assets when enabled.
package assets

import "io/fs"

// FS returns nil when PHP's bundled font and background directories are excluded.
func FS() fs.FS { return nil }
