package main

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// The persona dashboard: plain HTML, CSS and ES modules with no build step.

//go:embed admin_web
var adminWebFiles embed.FS

// registerAdminWebRoutes serves the dashboard's pages and files. The pages hold
// no data, so they need no session; app.js sends signed-out visitors to /sign-in.
// Their security headers come from adminSecurityHeaders on the engine.
func registerAdminWebRoutes(r gin.IRouter) {
	const (
		html = "text/html; charset=utf-8"
		css  = "text/css; charset=utf-8"
		js   = "text/javascript; charset=utf-8"
	)
	for _, page := range []string{"/", "/people", "/sign-in"} {
		r.GET(page, serveAdminWebFile("index.html", html))
	}
	r.GET("/app.css", serveAdminWebFile("app.css", css))
	for _, script := range []string{"app.js", "dom.js", "parts.js", "people.js", "plans.js", "views.js"} {
		r.GET("/"+script, serveAdminWebFile(script, js))
	}
	for name, font := range shareFonts {
		r.GET("/fonts/"+name, func(c *gin.Context) {
			c.Header("Cache-Control", "public, max-age=31536000, immutable")
			c.Data(http.StatusOK, "font/woff2", font)
		})
	}
}

func serveAdminWebFile(name, contentType string) gin.HandlerFunc {
	content, err := adminWebFiles.ReadFile("admin_web/" + name)
	if err != nil {
		panic(err) // the file is embedded, so this is a wrong name in the code
	}
	etag := fmt.Sprintf(`"%x"`, sha256.Sum256(content))
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-cache")
		c.Header("Content-Type", contentType)
		c.Header("ETag", etag)
		http.ServeContent(c.Writer, c.Request, name, time.Time{}, bytes.NewReader(content))
	}
}
