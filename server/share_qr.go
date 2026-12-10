package main

import (
	"fmt"
	"html/template"
	"strings"

	"rsc.io/qr"
)

// shareQRQuietZone is the blank border, in modules, that scanners need
// around a QR code.
const shareQRQuietZone = 4

// shareQRSVG renders text as an inline SVG QR code for the desktop page, so
// a visitor can open the plan on their phone. Horizontal runs of dark
// modules become one path segment each, which keeps the markup small.
func shareQRSVG(text string) template.HTML {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return ""
	}
	n := code.Size
	var path strings.Builder
	for y := 0; y < n; y++ {
		for x := 0; x < n; {
			if !code.Black(x, y) {
				x++
				continue
			}
			start := x
			for x < n && code.Black(x, y) {
				x++
			}
			fmt.Fprintf(&path, "M%d %dh%dv1h-%dz", start+shareQRQuietZone, y+shareQRQuietZone, x-start, x-start)
		}
	}
	side := n + 2*shareQRQuietZone
	return template.HTML(fmt.Sprintf(
		`<svg class="qr" viewBox="0 0 %d %d" role="img" aria-label="QR code for this plan" shape-rendering="crispEdges"><rect width="%d" height="%d" fill="#fff"/><path fill="#111113" d="%s"/></svg>`,
		side, side, side, side, path.String(),
	))
}
