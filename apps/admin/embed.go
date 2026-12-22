// Package admin holds the dashboard pages, bundled into the server binary.
package admin

import "embed"

//go:embed *.html *.css *.js *.png *.svg
var Files embed.FS
