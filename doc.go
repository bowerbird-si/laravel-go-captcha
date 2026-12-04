// Package captcha is a self-hosted image captcha for Laravel for Go, a port of
// the PHP package mews/captcha. Every image is a challenge with its own id; a
// successful check consumes it atomically, and a challenge only answers the
// profile it was issued for.
package captcha
