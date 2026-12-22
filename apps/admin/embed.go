// Package admin holds the dashboard pages, bundled into the server binary.
package admin

import "embed"

//go:embed *.html *.css *.js *.png
var Files embed.FS
