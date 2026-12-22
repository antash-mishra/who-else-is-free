// Package admin holds the dashboard pages, bundled into the server binary.
package admin

import "embed"

//go:embed *.html *.css *.js
var Files embed.FS
